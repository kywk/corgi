import { createHash } from 'node:crypto'
import { validJSON } from './json.js'
import { UnverifiedCardError, decode, verifyCard, verifyJWS } from './signature.js'

export { outputData } from './json.js'
export { UnverifiedCardError, verifyCard } from './signature.js'

export const receiptURI = 'https://corgi.internal/ext/receipt/v1'
export const resourcesURI = 'https://corgi.internal/ext/resources/v1'
export const usageURI = 'https://corgi.internal/ext/usage/v1'

export class ProblemDetail extends Error {
  constructor(status, body, retryAfter) {
    super(body?.detail || body?.title || 'HTTP ' + status)
    this.name = 'ProblemDetail'
    this.status = status
    this.type = body?.type ?? 'about:blank'
    this.title = body?.title
    this.detail = body?.detail
    this.instance = body?.instance
    // Stable name of the reason, and the values that detail uses. Both can be absent.
    this.code = body?.code
    this.params = body?.params
    this.body = body
    // Seconds that a 429 or 503 asks to wait.
    this.retryAfter = /^\d+$/.test(retryAfter ?? '') ? Number(retryAfter) : undefined
  }
}

function segment(value) {
  if (typeof value !== 'string' || !value.trim() || ['.', '..'].includes(value) || /[/\\]/.test(value))
    throw new TypeError('Invalid path segment')
  return encodeURIComponent(value)
}

function root(base) {
  const u = new URL(base)
  if (!['http:', 'https:'].includes(u.protocol) || u.username || u.password || u.search || u.hash)
    throw new TypeError('Invalid gateway URL')
  return u.href.replace(/\/+$/, '') + '/v1'
}

async function send(url, headers, method, body, { fetch = globalThis.fetch, timeoutMs = 30000, signal } = {}) {
  const response = await fetch(url, {
    method, redirect: 'manual', signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]) : AbortSignal.timeout(timeoutMs),
    headers: { ...headers, ...(body && { 'Content-Type': headers['A2A-Version'] ? 'application/a2a+json' : 'application/json' }) },
    body: JSON.stringify(body)
  })
  if (response.ok || (response.status === 304 && 'If-None-Match' in headers)) return response
  throw new ProblemDetail(response.status, await response.json().catch(() => null), response.headers.get('retry-after'))
}

async function request(url, headers, method, body, options) {
  const response = await send(url, headers, method, body, options)
  const etag = response.headers.get('etag')
  if (response.status === 304) return { notModified: true, etag }
  if (headers.Accept === 'text/event-stream') return response.body
  return { ...(headers['Corgi-Message-Id'] && { headers: response.headers }), data: response.status === 204 ? undefined : await response.json(), etag, notModified: false }
}

export async function revokeAllClientKeys(base, session, workspace, client, reason) {
  if (!session || /[;\s]/.test(session)) throw new TypeError('Invalid session')
  await request(root(base) + '/admin/workspaces/' + segment(workspace) + '/access-clients/' + segment(client) + '/revoke-all',
    { Cookie: 'gateway_admin_session=' + session }, 'POST', { reason })
}

function project(id) { return '/projects/' + segment(id) }
function children(id) { return project(id) + '/subprojects' }
function query(params) {
  const q = new URLSearchParams(params)
  return q.size ? '?' + q : ''
}

function checkMessageId(id) {
  if (typeof id !== 'string' || !id || !id.isWellFormed()) throw new TypeError('Invalid message ID')
}

const recoveryURI = 'https://corgi.internal/ext/recovery/v1'
const a2aHeaders = { 'A2A-Version': '1.0', 'A2A-Extensions': receiptURI + ', ' + resourcesURI + ', ' + usageURI }

export class Client {
  #base
  #auth
  #options
  constructor(base, token, options = {}) {
    this.#options = options
    this.#base = root(base)
    this.#auth = { Authorization: 'Bearer ' + token }
  }

  listAgents(projectIdOrSlug, etag, cursor) {
    const path = project(projectIdOrSlug) + '/agents' + query(cursor ? { cursor } : {})
    return request(this.#base + path, { ...this.#auth, ...(etag && { 'If-None-Match': etag }) }, 'GET', undefined, this.#options)
  }

  async #call(path, method = 'GET', body, headers) {
    return (await request(this.#base + path, { ...this.#auth, ...headers }, method, body, this.#options)).data
  }

  async #callRaw(path, method = 'GET', body, headers) {
    const response = await send(this.#base + path, { ...this.#auth, ...headers }, method, body, this.#options)
    return response.arrayBuffer()
  }

  getAgent(p, alias) { return this.#call(project(p) + '/agents/' + segment(alias)) }
  fetchJWKS() { return this.#call('/.well-known/jwks.json') }
  listSubprojects(p, filters = {}) { return this.#call(children(p) + query(filters)) }
  // Sends the request at most once. When the connection drops after sending, the
  // outcome is unknown. Retry with the same key, or look the subproject up first.
  createSubproject(p, externalProjectId, name, key) {
    if (!key?.trim()) throw new TypeError('Missing Idempotency-Key')
    return this.#call(children(p), 'POST', { externalProjectId, name }, { 'Idempotency-Key': key })
  }
  getSubproject(p, id) { return this.#call(children(p) + '/' + segment(id)) }
  updateSubproject(p, id, name, revision) {
    return this.#call(children(p) + '/' + segment(id), 'PATCH', { name, revision })
  }
  archiveSubproject(p, id, reason, revision) {
    return this.#call(children(p) + '/' + segment(id) + '/archive', 'POST', { reason, revision })
  }

  #agentPath(agent) {
    const prefix = this.#base + '/projects/'
    const suffix = '/agents/' + segment(agent.alias) + '/.well-known/agent-card.json'
    const card = agent.cardUrl
    if (typeof card !== 'string' || !card.startsWith(prefix) || !card.endsWith(suffix))
      throw new TypeError('Untrusted card URL')
    const id = decodeURIComponent(card.slice(prefix.length, -suffix.length))
    if (card !== prefix + segment(id) + suffix) throw new TypeError('Untrusted card URL')
    return project(id) + '/agents/' + segment(agent.alias)
  }

  #a2aPath(agent, path) {
    return this.#agentPath(agent) + '/http/v1/' + path
  }

  #a2a(agent, path, method, body) {
    return this.#call(this.#a2aPath(agent, path), method, body, a2aHeaders)
  }

  #a2aRaw(agent, path, method, body) {
    return this.#callRaw(this.#a2aPath(agent, path), method, body, a2aHeaders).then(validJSON)
  }

  // Returns the exact text of the Agent Card. With the cardKeys option, throws
  // UnverifiedCardError unless the card passes verifyCard.
  async getCard(agent) {
    const bytes = await this.#callRaw(this.#agentPath(agent) + '/.well-known/agent-card.json')
    const { cardKeys } = this.#options
    if (cardKeys !== undefined && !verifyCard(bytes, cardKeys)) throw new UnverifiedCardError()
    return validJSON(bytes)
  }

  async supportsRecovery(agent) {
    const cardPath = this.#agentPath(agent) + '/.well-known/agent-card.json'
    const card = this.#options.cardKeys === undefined ? await this.#call(cardPath) : JSON.parse(await this.getCard(agent))
    const extensions = card?.capabilities?.extensions
    return Array.isArray(extensions) && extensions.some(ext => ext?.uri === recoveryURI &&
      ext.params?.lookupByMessageId === true && ext.params.retention === 'taskLifetime')
  }

  async getTaskByMessageId(agent, messageId) {
    checkMessageId(messageId)
    const target = { alias: agent.alias, cardUrl: agent.cardUrl }
    const url = this.#recoveryURL(target)
    if (!await this.supportsRecovery(target)) throw new Error('Recovery v1 unsupported')
    return this.#lookupMessage(url, messageId)
  }

  // Like getTaskByMessageId without reading the Agent Card, so it also works while
  // the alias is paused and serves no card. It never verifies the card, even with
  // the cardKeys option. Use it to reconcile messages sent to an Agent that you
  // already know to support recovery/v1. A Gateway that does not echo the
  // extension causes an error, never null.
  async recoverTask(agent, messageId) {
    checkMessageId(messageId)
    return this.#lookupMessage(this.#recoveryURL(agent), messageId)
  }

  #recoveryURL(agent) { return this.#base + this.#a2aPath(agent, 'tasks?pageSize=1') }

  async #lookupMessage(url, messageId) {
    const { data, headers } = await request(url, {
      ...this.#auth, ...a2aHeaders, 'A2A-Extensions': recoveryURI,
      'Corgi-Message-Id': Buffer.from(messageId).toString('base64url')
    }, 'GET', undefined, this.#options)
    const lookup = headers.get('Corgi-Lookup')
    if (!headers.get('A2A-Extensions')?.split(',').some(uri => uri.trim() === recoveryURI) ||
        !Array.isArray(data?.tasks)) throw new Error('Incomplete recovery response')
    if (lookup === 'unknown' && data.tasks.length === 0) return null
    if (lookup === 'found' && data.tasks.length === 1) {
      segment(data.tasks[0]?.id)
      return data.tasks[0]
    }
    throw new Error('Inconsistent recovery response')
  }

  async *subscribeToTask(agent, id) {
    for await (const event of this.#subscribe(agent, id)) yield JSON.parse(event.toString())
  }

  async *streamMessage(agent, body) {
    for await (const event of this.#streamMessage(agent, body)) yield JSON.parse(event.toString())
  }

  // The Raw variants yield the exact JSON text of each event. Lines of a
  // multi-line event are joined with "\n".
  async *subscribeToTaskRaw(agent, id) {
    for await (const event of this.#subscribe(agent, id)) yield validJSON(event)
  }

  async *streamMessageRaw(agent, body) {
    for await (const event of this.#streamMessage(agent, body)) yield validJSON(event)
  }

  #subscribe(agent, id) {
    return this.#stream(this.#base + this.#a2aPath(agent, 'tasks/' + segment(id) + ':subscribe'), {})
  }

  #streamMessage(agent, body) {
    return this.#stream(this.#base + this.#a2aPath(agent, 'message:stream'), body)
  }

  // Yields the bytes of each event. SSE syntax is ASCII, so lines are split as
  // Latin-1 and the UTF-8 content passes through unchanged.
  async *#stream(url, body) {
    const stream = await request(url, { ...this.#auth, ...a2aHeaders, Accept: 'text/event-stream' },
      'POST', body, this.#options)
    if (!stream) return
    let line = ''
    let skipLF = false
    let first = true
    const data = []
    for await (const chunk of stream) {
      for (const char of Buffer.from(chunk).toString('latin1')) {
        if (skipLF) {
          skipLF = false
          if (char === '\n') continue
        }
        if (char !== '\r' && char !== '\n') {
          line += char
          continue
        }
        skipLF = char === '\r'
        if (first && line.startsWith('\xEF\xBB\xBF')) line = line.slice(3)
        first = false
        if (!line && data.length) {
          yield Buffer.from(data.join('\n'), 'latin1')
          data.length = 0
        } else if (line === 'data' || line.startsWith('data:')) {
          data.push(line.slice(line.startsWith('data: ') ? 6 : 5))
        }
        line = ''
      }
    }
  }

  sendMessage(agent, body) { return this.#a2a(agent, 'message:send', 'POST', body) }
  getTask(agent, id) { return this.#a2a(agent, 'tasks/' + segment(id), 'GET') }
  cancelTask(agent, id) { return this.#a2a(agent, 'tasks/' + segment(id) + ':cancel', 'POST', {}) }

  // Same requests as above, returning the exact response text.
  sendMessageRaw(agent, body) { return this.#a2aRaw(agent, 'message:send', 'POST', body) }
  getTaskRaw(agent, id) { return this.#a2aRaw(agent, 'tasks/' + segment(id), 'GET') }
  cancelTaskRaw(agent, id) { return this.#a2aRaw(agent, 'tasks/' + segment(id) + ':cancel', 'POST', {}) }
}

export function verifyReceipt(receipt, jwks, taskId, output) {
  try {
    const parts = receipt.jws.split('.')
    if (parts.length !== 3) return false
    const [header, payload, signature] = parts
    if (!verifyJWS(JSON.parse(decode(header)), header + '.' + payload, signature, jwks)) return false
    const claims = JSON.parse(decode(payload))
    return claims.taskId === taskId && claims.outputSha256 === createHash('sha256').update(output).digest('hex') &&
      ['receiptId', 'taskId', 'attemptId', 'agentId', 'issuedAt', 'outputSha256'].every(
        k => typeof claims[k] === 'string' && claims[k].length > 0 && claims[k] === receipt[k])
  } catch { return false }
}

export const stopURI = 'https://corgi.internal/ext/stop/v1'

export function confirmedStop(task, taskId, attemptId, agentId) {
  const e = task?.metadata?.[stopURI]
  if (!e || task.status?.state !== 'TASK_STATE_CANCELED' || task.id !== taskId) return false
  if (![taskId, attemptId, agentId].every(id => typeof id === 'string' && id.trim())) return false
  if (e.taskId !== taskId || e.attemptId !== attemptId || e.agentId !== agentId) return false
  const times = [e.canceledAtMs, e.stoppedAtMs, e.releasedAtMs]
  return times.every(Number.isSafeInteger) && times[0] > 0 &&
    times[0] <= times[1] && times[1] <= times[2] && times[2] <= Date.now()
}

// Lists the Skill and Harness versions given to the Agent for the latest attempt.
// Returns null when the Task has no readable record.
export function usedResources(task) {
  const { skills, harnesses } = task?.metadata?.[resourcesURI] ?? {}
  if (!Array.isArray(skills) || !Array.isArray(harnesses)) return null
  const read = item => ({ resourceId: item?.resourceId, slug: item?.slug, revision: item?.revision, sha256: item?.sha256, confirmed: item?.confirmed === true })
  return { skills: skills.map(read), harnesses: harnesses.map(read) }
}

// Reads what the Agent reported for the latest attempt. The Gateway does not verify
// it, and the receipt does not cover it. Fields that the Agent did not report are
// undefined. Returns null when the Task has no readable record, which does not mean
// that the task was free.
export function reportedUsage(task) {
  const record = task?.metadata?.[usageURI]
  const { attemptId, modelProfile, estimatedCost, currency } = record ?? {}
  const inputTokens = record?.inputTokens ?? undefined
  const outputTokens = record?.outputTokens ?? undefined
  const readable = count => count === undefined || (Number.isSafeInteger(count) && count >= 0)
  if (typeof estimatedCost !== 'string' || typeof currency !== 'string' || !readable(inputTokens) || !readable(outputTokens)) return null
  return { attemptId, modelProfile, inputTokens, outputTokens, estimatedCost, currency }
}
