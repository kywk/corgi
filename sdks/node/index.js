import { createHash, createPublicKey, verify } from 'node:crypto'

export const receiptURI = 'https://corgi.internal/ext/receipt/v1'
export const resourcesURI = 'https://corgi.internal/ext/resources/v1'

export class ProblemDetail extends Error {
  constructor(status, body, retryAfter) {
    super(body?.detail || body?.title || 'HTTP ' + status)
    this.name = 'ProblemDetail'
    this.status = status
    this.type = body?.type ?? 'about:blank'
    this.title = body?.title
    this.detail = body?.detail
    this.instance = body?.instance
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

async function request(url, headers, method, body, { fetch = globalThis.fetch, timeoutMs = 30000, signal } = {}) {
  const response = await fetch(url, {
    method, redirect: 'manual', signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]) : AbortSignal.timeout(timeoutMs),
    headers: { ...headers, ...(body && { 'Content-Type': headers['A2A-Version'] ? 'application/a2a+json' : 'application/json' }) },
    body: JSON.stringify(body)
  })
  const etag = response.headers.get('etag')
  if (response.status === 304 && 'If-None-Match' in headers) return { notModified: true, etag }
  if (!response.ok) throw new ProblemDetail(response.status, await response.json().catch(() => null), response.headers.get('retry-after'))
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

const recoveryURI = 'https://corgi.internal/ext/recovery/v1'
const a2aHeaders = { 'A2A-Version': '1.0', 'A2A-Extensions': receiptURI + ', ' + resourcesURI }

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

  getAgent(p, alias) { return this.#call(project(p) + '/agents/' + segment(alias)) }
  fetchJWKS() { return this.#call('/.well-known/jwks.json') }
  listSubprojects(p, filters = {}) { return this.#call(children(p) + query(filters)) }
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

  async supportsRecovery(agent) {
    const cardPath = this.#agentPath(agent) + '/.well-known/agent-card.json'
    const card = await this.#call(cardPath)
    const extensions = card?.capabilities?.extensions
    return Array.isArray(extensions) && extensions.some(ext => ext?.uri === recoveryURI &&
      ext.params?.lookupByMessageId === true && ext.params.retention === 'taskLifetime')
  }

  async #recoveryURL(agent, path) {
    const target = { alias: agent.alias, cardUrl: agent.cardUrl }
    const url = this.#base + this.#a2aPath(target, path)
    if (!await this.supportsRecovery(target)) throw new Error('Recovery v1 unsupported')
    return url
  }

  async getTaskByMessageId(agent, messageId) {
    if (typeof messageId !== 'string' || !messageId || !messageId.isWellFormed())
      throw new TypeError('Invalid message ID')
    const url = await this.#recoveryURL(agent, 'tasks?pageSize=1')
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
    const url = this.#base + this.#a2aPath(agent, 'tasks/' + segment(id) + ':subscribe')
    yield* this.#stream(url, {})
  }

  async *streamMessage(agent, body) {
    yield* this.#stream(this.#base + this.#a2aPath(agent, 'message:stream'), body)
  }

  async *#stream(url, body) {
    const stream = await request(url, { ...this.#auth, ...a2aHeaders, Accept: 'text/event-stream' },
      'POST', body, this.#options)
    if (!stream) return
    let line = ''
    let skipLF = false
    const data = []
    for await (const chunk of stream.pipeThrough(new TextDecoderStream())) {
      for (const char of chunk) {
        if (skipLF) {
          skipLF = false
          if (char === '\n') continue
        }
        if (char !== '\r' && char !== '\n') {
          line += char
          continue
        }
        skipLF = char === '\r'
        if (!line && data.length) {
          yield JSON.parse(data.join('\n'))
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
}

function decode(value) {
  const bytes = Buffer.from(value, 'base64url')
  if (bytes.toString('base64url') !== value) throw new Error('Invalid base64url')
  return bytes
}

export function verifyReceipt(receipt, jwks, taskId, output) {
  try {
    const parts = receipt.jws.split('.')
    if (parts.length !== 3) return false
    const [header, payload, signature] = parts
    const h = JSON.parse(decode(header))
    if (h.alg !== 'EdDSA' || typeof h.kid !== 'string' || !h.kid || 'crit' in h || 'b64' in h) return false
    const key = jwks.keys.find(k => k.kid === h.kid)
    if (key.kty !== 'OKP' || key.crv !== 'Ed25519' || decode(key.x).length !== 32 ||
        (key.alg && key.alg !== h.alg) || (key.use && key.use !== 'sig')) return false
    const pub = createPublicKey({ key: { kty: key.kty, crv: key.crv, x: key.x }, format: 'jwk' })
    if (!verify(null, Buffer.from(header + '.' + payload), pub, decode(signature))) return false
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
