import { getApiUrl } from "./common";

interface AuthResponse {
    token: string;
}

interface AuthRequest {
    username: string;
    password: string;
}

export interface AuthProvider {
    id: string;
    name: string;
    description: string;
    type: string;
}

interface AuthProvidersResponse {
    providers: AuthProvider[];
}

export class AuthError extends Error {
    // HTTP status code
    status: number;

    constructor(status: number) {
        super(`auth request failed with status ${status}`);
        this.status = status;
    }
}

async function authRequest(
    endpoint: string,
    body: AuthRequest,
): Promise<AuthResponse> {
    const res = await fetch(`${getApiUrl()}/${endpoint}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
    });
    if (!res.ok) {
        throw new AuthError(res.status);
    }
    return (await res.json()) as AuthResponse;
}

export function loginRequest(
    username: string,
    password: string,
): Promise<AuthResponse> {
    return authRequest("login", { username, password });
}

export function registerRequest(
    username: string,
    password: string,
): Promise<AuthResponse> {
    return authRequest("register", { username, password });
}

export async function getAuthProviders(): Promise<AuthProvider[]> {
    const res = await fetch(`${getApiUrl()}/auth/providers`);
    if (!res.ok) {
        throw new AuthError(res.status);
    }
    const data = (await res.json()) as AuthProvidersResponse;
    return data.providers ?? [];
}

export function authLoginUrl(providerId: string): string {
    return `${getApiUrl()}/auth/providers/${encodeURIComponent(providerId)}/login`;
}

export async function exchangeLoginCode(code: string): Promise<AuthResponse> {
    const res = await fetch(`${getApiUrl()}/auth/exchange`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code }),
    });
    if (!res.ok) {
        throw new AuthError(res.status);
    }
    return (await res.json()) as AuthResponse;
}
