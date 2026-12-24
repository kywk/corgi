import { createPublicKey, verify } from 'node:crypto'
import { canonicalJSON, decodeUTF8, strictJSON } from './json.js'

export function decode(value) {
  const bytes = Buffer.from(value, 'base64url')
  if (bytes.toString('base64url') !== value) throw new Error('Invalid base64url')
  return bytes
}

// Checks an Ed25519 signature with the key that the header names. May throw.
export function verifyJWS(header, input, signature, jwks) {
  if (header.alg !== 'EdDSA' || typeof header.kid !== 'string' || !header.kid || 'crit' in header || 'b64' in header) return false
  const key = jwks.keys.find(k => k.kid === header.kid)
  if (key.kty !== 'OKP' || key.crv !== 'Ed25519' || decode(key.x).length !== 32 ||
      (key.alg && key.alg !== header.alg) || (key.use && key.use !== 'sig')) return false
  const pub = createPublicKey({ key: { kty: key.kty, crv: key.crv, x: key.x }, format: 'jwk' })
  return verify(null, Buffer.from(input), pub, decode(signature))
}

export class UnverifiedCardError extends Error {
  constructor() {
    super('Unverified agent card')
    this.name = 'UnverifiedCardError'
  }
}

// Checks the signatures of an Agent Card offline. One valid Ed25519 signature
// by a key in jwks is enough. Pass the exact text or bytes from getCard.
export function verifyCard(card, jwks) {
  try {
    const { signatures, ...fields } = strictJSON(typeof card === 'string' ? card : decodeUTF8(card))
    const payload = Buffer.from(canonicalJSON(fields)).toString('base64url')
    return signatures.some(entry => {
      try {
        const header = strictJSON(decodeUTF8(decode(entry.protected)))
        return verifyJWS(header, entry.protected + '.' + payload, entry.signature, jwks)
      } catch { return false }
    })
  } catch { return false }
}
