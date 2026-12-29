import { getApiUrl } from "./common";

interface ProviderResponse {
    id: string;
    name: string;
    description: string;
    auth: string;
    configured: boolean;
    installable?: boolean;
    scopes?: string[];
}

interface ProvidersResponse {
    providers: ProviderResponse[];
}

interface LinkedProviderResponse {
    id: string;
    name: string;
    provider_user_id: string;
    username?: string;
    email?: string;
}

interface LinkedProvidersResponse {
    providers: LinkedProviderResponse[];
}

interface LinkResponse {
    url: string;
}

export interface Provider {
    id: string;
    name: string;
    description: string;
    auth: string;
    configured: boolean;
    installable: boolean;
    scopes: string[];
}

export interface LinkedProvider {
    id: string;
    name: string;
    providerUserId: string;
    username?: string;
    email?: string;
}

export class ProviderError extends Error {
    // HTTP status code
    status: number;

    constructor(status: number) {
        super(`provider request failed with status ${status}`);
        this.status = status;
    }
}

export async function getProviders(): Promise<Provider[]> {
    const res = await fetch(`${getApiUrl()}/providers`);
    if (!res.ok) {
        throw new ProviderError(res.status);
    }

    const data = (await res.json()) as ProvidersResponse;
    return (data.providers ?? []).map((provider) => ({
        id: provider.id,
        name: provider.name,
        description: provider.description,
        auth: provider.auth,
        configured: provider.configured,
        installable: provider.installable ?? false,
        scopes: provider.scopes ?? [],
    }));
}

export async function getLinkedProviders(
    token: string,
): Promise<LinkedProvider[]> {
    const res = await fetch(`${getApiUrl()}/users/me/providers`, {
        headers: { Authorization: `Bearer ${token}` },
    });
    if (!res.ok) {
        throw new ProviderError(res.status);
    }

    const data = (await res.json()) as LinkedProvidersResponse;
    return (data.providers ?? []).map((provider) => ({
        id: provider.id,
        name: provider.name,
        providerUserId: provider.provider_user_id,
        ...(provider.username ? { username: provider.username } : {}),
        ...(provider.email ? { email: provider.email } : {}),
    }));
}

export async function linkProvider(
    token: string,
    providerId: string,
): Promise<string> {
    const res = await fetch(
        `${getApiUrl()}/providers/${encodeURIComponent(providerId)}/link`,
        {
            method: "POST",
            // The backend stores the OAuth state in a cookie.
            credentials: "include",
            headers: { Authorization: `Bearer ${token}` },
        },
    );
    if (!res.ok) {
        throw new ProviderError(res.status);
    }

    const data = (await res.json()) as LinkResponse;
    return data.url;
}

export async function installProvider(
    token: string,
    providerId: string,
): Promise<string> {
    const res = await fetch(
        `${getApiUrl()}/providers/${encodeURIComponent(providerId)}/install`,
        {
            method: "POST",
            credentials: "include",
            headers: { Authorization: `Bearer ${token}` },
        },
    );
    if (!res.ok) {
        throw new ProviderError(res.status);
    }

    const data = (await res.json()) as LinkResponse;
    return data.url;
}

export async function unlinkProvider(
    token: string,
    providerId: string,
): Promise<void> {
    const res = await fetch(
        `${getApiUrl()}/users/me/providers/${encodeURIComponent(providerId)}`,
        {
            method: "DELETE",
            headers: { Authorization: `Bearer ${token}` },
        },
    );
    if (!res.ok) {
        throw new ProviderError(res.status);
    }
}
