/**
 * Passkeys in the browser. The mail server sends WebAuthn options as JSON (`{publicKey: {...}}`, binary
 * values base64url) and takes the credential back as JSON. Browsers with WebAuthn's JSON helpers
 * (`parseRequestOptionsFromJSON`, `toJSON`) do the conversion; for the rest a small one here covers the
 * fields the mail server sends and reads.
 */
import type { PasskeyCreationOptions, PasskeyCredential, PasskeyRequestOptions } from '@eigenpost/api/types'

/** Whether this browser can use a passkey at all. */
export function passkeysAvailable(): boolean {
  return typeof window !== 'undefined' && 'PublicKeyCredential' in window && typeof navigator.credentials?.get === 'function'
}

/** The person closed the browser's passkey prompt, or it timed out: nothing to report as a failure. */
export function passkeyCancelled(err: unknown): boolean {
  return err instanceof DOMException && (err.name === 'NotAllowedError' || err.name === 'AbortError')
}

/** Asks the browser for a passkey with the server's request options. */
export async function getPasskey(options: PasskeyRequestOptions): Promise<PasskeyCredential> {
  const credential = await navigator.credentials.get({ publicKey: requestOptions(options.publicKey) })
  if (!(credential instanceof PublicKeyCredential)) throw new DOMException('No passkey was chosen.', 'NotAllowedError')
  return credentialJSON(credential)
}

/** Asks the browser to make a passkey with the server's creation options. */
export async function createPasskey(options: PasskeyCreationOptions): Promise<PasskeyCredential> {
  const credential = await navigator.credentials.create({ publicKey: creationOptions(options.publicKey) })
  if (!(credential instanceof PublicKeyCredential)) throw new DOMException('No passkey was made.', 'NotAllowedError')
  return credentialJSON(credential)
}

function requestOptions(json: PublicKeyCredentialRequestOptionsJSON): PublicKeyCredentialRequestOptions {
  if (typeof PublicKeyCredential.parseRequestOptionsFromJSON === 'function') return PublicKeyCredential.parseRequestOptionsFromJSON(json)
  return {
    challenge: fromBase64url(json.challenge),
    timeout: json.timeout,
    rpId: json.rpId,
    userVerification: userVerification(json.userVerification),
    allowCredentials: json.allowCredentials?.map(descriptor),
  }
}

function creationOptions(json: PublicKeyCredentialCreationOptionsJSON): PublicKeyCredentialCreationOptions {
  if (typeof PublicKeyCredential.parseCreationOptionsFromJSON === 'function') return PublicKeyCredential.parseCreationOptionsFromJSON(json)
  return {
    challenge: fromBase64url(json.challenge),
    rp: json.rp,
    user: { id: fromBase64url(json.user.id), name: json.user.name, displayName: json.user.displayName },
    pubKeyCredParams: json.pubKeyCredParams,
    timeout: json.timeout,
    authenticatorSelection: json.authenticatorSelection,
    attestation: attestation(json.attestation),
    excludeCredentials: json.excludeCredentials?.map(descriptor),
  }
}

function descriptor(json: PublicKeyCredentialDescriptorJSON): PublicKeyCredentialDescriptor {
  return { type: 'public-key', id: fromBase64url(json.id), transports: json.transports?.filter(isTransport) }
}

function isTransport(value: string): value is AuthenticatorTransport {
  return value === 'ble' || value === 'hybrid' || value === 'internal' || value === 'nfc' || value === 'usb'
}

function userVerification(value: string | undefined): UserVerificationRequirement | undefined {
  return value === 'required' || value === 'preferred' || value === 'discouraged' ? value : undefined
}

function attestation(value: string | undefined): AttestationConveyancePreference | undefined {
  return value === 'none' || value === 'indirect' || value === 'direct' || value === 'enterprise' ? value : undefined
}

function credentialJSON(credential: PublicKeyCredential): PasskeyCredential {
  if (typeof credential.toJSON === 'function') return credential.toJSON()
  const common = {
    id: credential.id,
    rawId: toBase64url(credential.rawId),
    type: credential.type,
    clientExtensionResults: {},
    authenticatorAttachment: credential.authenticatorAttachment ?? undefined,
  }
  const response = credential.response
  if (response instanceof AuthenticatorAttestationResponse) {
    return {
      ...common,
      response: {
        clientDataJSON: toBase64url(response.clientDataJSON),
        attestationObject: toBase64url(response.attestationObject),
        authenticatorData: toBase64url(response.getAuthenticatorData()),
        publicKeyAlgorithm: response.getPublicKeyAlgorithm(),
        transports: response.getTransports(),
      },
    }
  }
  if (response instanceof AuthenticatorAssertionResponse) {
    return {
      ...common,
      response: {
        clientDataJSON: toBase64url(response.clientDataJSON),
        authenticatorData: toBase64url(response.authenticatorData),
        signature: toBase64url(response.signature),
        userHandle: response.userHandle === null ? undefined : toBase64url(response.userHandle),
      },
    }
  }
  throw new TypeError('Unknown passkey response')
}

function fromBase64url(value: string): ArrayBuffer {
  const base64 = value.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(value.length / 4) * 4, '=')
  const binary = atob(base64)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
  return bytes.buffer
}

function toBase64url(buffer: ArrayBuffer): string {
  let binary = ''
  for (const byte of new Uint8Array(buffer)) binary += String.fromCharCode(byte)
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}
