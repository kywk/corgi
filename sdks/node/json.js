// Decodes bytes without replacing anything, so the text still holds the original JSON.
export function decodeUTF8(bytes) {
  return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes)
}

export function validJSON(bytes) {
  const text = decodeUTF8(bytes)
  JSON.parse(text)
  return text
}

const space = /[ \t\r\n]/

function skipSpace(text, i) {
  while (i < text.length && space.test(text[i])) i++
  return i
}

function stringEnd(text, i) {
  for (i++; text[i] !== '"'; i++) if (text[i] === '\\') i++
  return i + 1
}

// Parses JSON and rejects what JSON.parse would silently change: duplicate
// keys, unpaired surrogates and numbers outside binary64.
export function strictJSON(text) {
  let extraKeys = 1 // The reviver also visits the root.
  const value = JSON.parse(text, function (key, item) {
    if (!Array.isArray(this)) extraKeys--
    if (!key.isWellFormed() || (typeof item === 'string' && !item.isWellFormed()) || item === Infinity || item === -Infinity)
      throw new SyntaxError('Not strict JSON')
    return item
  })
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== '"') continue
    i = skipSpace(text, stringEnd(text, i))
    if (text[i] === ':') extraKeys++
  }
  if (extraKeys) throw new SyntaxError('Duplicate key')
  return value
}

// Writes RFC 8785 canonical JSON for a value from strictJSON.
export function canonicalJSON(value) {
  if (Array.isArray(value)) return '[' + value.map(canonicalJSON).join(',') + ']'
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  // The default sort compares UTF-16 code units, as RFC 8785 requires.
  return '{' + Object.keys(value).sort().map(key => JSON.stringify(key) + ':' + canonicalJSON(value[key])).join(',') + '}'
}

function valueEnd(text, i) {
  let depth = 0
  do {
    if (text[i] === '"') { i = stringEnd(text, i); continue }
    if (text[i] === '{' || text[i] === '[') depth++
    else if (text[i] === '}' || text[i] === ']') depth--
    i++
  } while (depth || (i < text.length && !/[\s,:{}[\]"]/.test(text[i])))
  return i
}

// Splits a valid JSON object or array into the original text of its direct
// keys and values.
function split(text) {
  const items = []
  for (let i = skipSpace(text, 0) + 1; ;) {
    i = skipSpace(text, i)
    if (text[i] === ',' || text[i] === ':') { i++; continue }
    if (text[i] === '}' || text[i] === ']') return items
    const end = valueEnd(text, i)
    items.push(text.slice(i, end))
    i = end
  }
}

const members = text => {
  const items = split(text)
  return new Map(items.flatMap((key, i) => i % 2 ? [] : [[JSON.parse(key), items[i + 1]]]))
}

// Returns no items for a missing or null field, and fails on any other type.
function children(text, open, read) {
  if (text === undefined || text === 'null') return read('[]')
  if (text[0] !== open) throw new TypeError('Unexpected JSON type')
  return read(text)
}
const object = text => children(text, '{', members)
const array = text => children(text, '[', split)

// Returns the original text of every artifacts[].parts[].data value in a Task,
// a {"task": ...} response or an {"artifactUpdate": ...} event.
export function outputData(raw) {
  if (typeof raw !== 'string' || !raw.isWellFormed()) throw new TypeError('Expected JSON text')
  JSON.parse(raw)
  const text = raw.slice(skipSpace(raw, 0))
  if (text[0] !== '{') throw new TypeError('Expected a JSON object')
  const top = members(text)
  const artifacts = top.has('artifactUpdate') ? [object(top.get('artifactUpdate')).get('artifact')]
    : array((top.has('task') ? object(top.get('task')) : top).get('artifacts'))
  return artifacts.flatMap(artifact => array(object(artifact).get('parts')))
    .map(object).filter(part => part.has('data')).map(part => part.get('data'))
}
