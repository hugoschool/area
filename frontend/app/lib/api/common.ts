interface RuntimeConfig {
    apiUrl?: string;
    version?: string;
    commit?: string;
}

declare global {
    interface Window {
        __AREA_CONFIG__?: RuntimeConfig;
    }
}

const DEFAULT_API_URL = import.meta.env.VITE_API_URL ?? "http://localhost:8080";
const API_URL_STORAGE_KEY = "api-url";

function getRuntimeApiUrl(): string | undefined {
    if (typeof window === "undefined") {
        return undefined;
    }
    const configured = window.__AREA_CONFIG__?.apiUrl;
    if (typeof configured !== "string" || configured.trim() === "") {
        return undefined;
    }
    return configured;
}

function normalizeApiUrl(value: string): string {
    const trimmed = value.trim();
    if (!trimmed) {
        throw new Error("empty backend URL");
    }

    const withScheme = /^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed)
        ? trimmed
        : `http://${trimmed}`;
    const url = new URL(withScheme);
    if (url.protocol !== "http:" && url.protocol !== "https:") {
        throw new Error("unsupported backend URL scheme");
    }

    return `${url.origin}${url.pathname.replace(/\/+$/, "")}`;
}

export function getDefaultApiUrl(): string {
    return normalizeApiUrl(getRuntimeApiUrl() ?? DEFAULT_API_URL);
}

export function getApiUrl(): string {
    if (typeof window === "undefined") {
        return getDefaultApiUrl();
    }

    const stored = window.localStorage.getItem(API_URL_STORAGE_KEY);
    if (stored === null) {
        return getDefaultApiUrl();
    }

    try {
        return normalizeApiUrl(stored);
    } catch {
        return getDefaultApiUrl();
    }
}

export function setApiUrl(value: string): string {
    const normalized = normalizeApiUrl(value);
    window.localStorage.setItem(API_URL_STORAGE_KEY, normalized);
    return normalized;
}

export function resetApiUrl(): void {
    window.localStorage.removeItem(API_URL_STORAGE_KEY);
}
