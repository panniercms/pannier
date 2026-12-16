import { t } from '@/lib/i18n';
import { xsrfToken } from '@/lib/media';

// Passkeys in the browser (ADR 0038, phase 2a). The server sends the options
// for navigator.credentials as JSON with its binary fields in base64url, and
// takes the answer back the same way. Browsers that have
// PublicKeyCredential.parse…FromJSON and toJSON do the conversions
// themselves; the fallbacks below do them for the others.

type Json = Record<string, unknown>;

// supported reports whether this browser can use passkeys at all.
export function passkeysSupported(): boolean {
    return typeof window !== 'undefined' && 'PublicKeyCredential' in window && !!navigator.credentials;
}

// conditionalAvailable reports whether the browser offers passkeys in a
// field's autofill (conditional mediation).
export async function conditionalAvailable(): Promise<boolean> {
    if (!passkeysSupported()) {
        return false;
    }
    const pkc = window.PublicKeyCredential as unknown as { isConditionalMediationAvailable?: () => Promise<boolean> };
    try {
        return (await pkc.isConditionalMediationAvailable?.()) ?? false;
    } catch {
        return false;
    }
}

function fromBase64url(s: string): ArrayBuffer {
    const b64 = s
        .replace(/-/g, '+')
        .replace(/_/g, '/')
        .padEnd(Math.ceil(s.length / 4) * 4, '=');
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
        out[i] = bin.charCodeAt(i);
    }
    return out.buffer;
}

function toBase64url(buf: ArrayBuffer | null | undefined): string | undefined {
    if (!buf) {
        return undefined;
    }
    const bytes = new Uint8Array(buf);
    let bin = '';
    for (const b of bytes) {
        bin += String.fromCharCode(b);
    }
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

type PKCStatic = {
    parseCreationOptionsFromJSON?: (o: Json) => PublicKeyCredentialCreationOptions;
    parseRequestOptionsFromJSON?: (o: Json) => PublicKeyCredentialRequestOptions;
};

function creationOptions(o: Json): PublicKeyCredentialCreationOptions {
    const pkc = window.PublicKeyCredential as unknown as PKCStatic;
    if (pkc.parseCreationOptionsFromJSON) {
        return pkc.parseCreationOptionsFromJSON(o);
    }
    const user = o.user as Json;
    return {
        ...(o as unknown as PublicKeyCredentialCreationOptions),
        challenge: fromBase64url(o.challenge as string),
        user: { ...(user as unknown as PublicKeyCredentialUserEntity), id: fromBase64url(user.id as string) },
        excludeCredentials: ((o.excludeCredentials as Json[] | undefined) ?? []).map((c) => ({
            ...(c as unknown as PublicKeyCredentialDescriptor),
            id: fromBase64url(c.id as string),
        })),
    };
}

function requestOptions(o: Json): PublicKeyCredentialRequestOptions {
    const pkc = window.PublicKeyCredential as unknown as PKCStatic;
    if (pkc.parseRequestOptionsFromJSON) {
        return pkc.parseRequestOptionsFromJSON(o);
    }
    return {
        ...(o as unknown as PublicKeyCredentialRequestOptions),
        challenge: fromBase64url(o.challenge as string),
        allowCredentials: ((o.allowCredentials as Json[] | undefined) ?? []).map((c) => ({
            ...(c as unknown as PublicKeyCredentialDescriptor),
            id: fromBase64url(c.id as string),
        })),
    };
}

// credentialJSON is the answer as JSON, as PublicKeyCredential.toJSON gives it.
function credentialJSON(cred: PublicKeyCredential): Json {
    const withJSON = cred as unknown as { toJSON?: () => Json };
    if (typeof withJSON.toJSON === 'function') {
        return withJSON.toJSON();
    }
    const r = cred.response as AuthenticatorResponse & {
        attestationObject?: ArrayBuffer;
        authenticatorData?: ArrayBuffer;
        signature?: ArrayBuffer;
        userHandle?: ArrayBuffer | null;
        getTransports?: () => string[];
    };
    const response: Json = { clientDataJSON: toBase64url(r.clientDataJSON) };
    if (r.attestationObject) {
        response.attestationObject = toBase64url(r.attestationObject);
        response.transports = r.getTransports?.() ?? [];
    } else {
        response.authenticatorData = toBase64url(r.authenticatorData);
        response.signature = toBase64url(r.signature);
        response.userHandle = toBase64url(r.userHandle);
    }
    return {
        id: cred.id,
        rawId: toBase64url(cred.rawId),
        type: cred.type,
        authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
        clientExtensionResults: cred.getClientExtensionResults(),
        response,
    };
}

// PasskeyError carries the server's message, or a cancelled request.
export class PasskeyError extends Error {
    constructor(
        message: string,
        // What the server answered with: "confirm" when the person must prove
        // who they are first.
        readonly kind: 'cancelled' | 'confirm' | 'server' = 'server',
        readonly errors?: Record<string, string[]>,
    ) {
        super(message);
    }
}

// postJSON posts body to the admin and returns the JSON answer, or throws a
// PasskeyError with the server's message.
export async function postJSON<T = Json>(url: string, body: unknown): Promise<T> {
    const res = await fetch(url, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-XSRF-TOKEN': xsrfToken() },
        body: JSON.stringify(body ?? {}),
    });
    const data = (await res.json().catch(() => ({}))) as Json;
    if (!res.ok) {
        const errors = data.errors as Record<string, string[]> | undefined;
        const message =
            (typeof data.message === 'string' && data.message) ||
            (errors ? Object.values(errors)[0]?.[0] : undefined) ||
            t('passkeys.error');
        throw new PasskeyError(message, data.confirm === true ? 'confirm' : 'server', errors);
    }
    return data as T;
}

// cancelled reports whether an error from navigator.credentials means the
// person (or a newer request) stopped it, rather than a failure.
function cancelled(e: unknown): boolean {
    return e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'AbortError');
}

// getPasskey asks the browser for an assertion for the options at
// optionsURL, and returns it as JSON. mediation "conditional" waits for the
// person to pick a passkey in the email field's autofill.
export async function getPasskey(
    optionsURL: string,
    body: unknown,
    signal?: AbortSignal,
    mediation?: 'conditional',
): Promise<Json> {
    const options = await postJSON<{ publicKey: Json }>(optionsURL, body);
    let cred: Credential | null;
    try {
        cred = await navigator.credentials.get({
            publicKey: requestOptions(options.publicKey),
            signal,
            ...(mediation ? { mediation } : {}),
        } as CredentialRequestOptions);
    } catch (e) {
        if (cancelled(e)) {
            throw new PasskeyError(t('passkeys.cancelled'), 'cancelled');
        }
        throw new PasskeyError(t('passkeys.error'));
    }
    if (!cred) {
        throw new PasskeyError(t('passkeys.cancelled'), 'cancelled');
    }
    return credentialJSON(cred as PublicKeyCredential);
}

// createPasskey asks the browser for a new passkey for the options at
// optionsURL, and returns it as JSON.
export async function createPasskey(optionsURL: string): Promise<Json> {
    const options = await postJSON<{ publicKey: Json }>(optionsURL, {});
    let cred: Credential | null;
    try {
        cred = await navigator.credentials.create({ publicKey: creationOptions(options.publicKey) });
    } catch (e) {
        if (e instanceof DOMException && e.name === 'InvalidStateError') {
            throw new PasskeyError(t('passkeys.alreadyOnDevice'));
        }
        if (cancelled(e)) {
            throw new PasskeyError(t('passkeys.cancelled'), 'cancelled');
        }
        throw new PasskeyError(t('passkeys.error'));
    }
    if (!cred) {
        throw new PasskeyError(t('passkeys.cancelled'), 'cancelled');
    }
    return credentialJSON(cred as PublicKeyCredential);
}
