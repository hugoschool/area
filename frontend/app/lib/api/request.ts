import { getApiUrl } from "./common";

export class ApiError extends Error {
    status: number;
    details: string[];

    constructor(status: number, message?: string, details: string[] = []) {
        super(message ?? `request failed with status ${status}`);
        this.name = "ApiError";
        this.status = status;
        this.details = details;
    }
}

interface RequestOptions {
    auth?: boolean;
}

export async function request<T>(
    path: string,
    init: RequestInit = {},
    options: RequestOptions = {},
): Promise<T> {
    const headers = new Headers(init.headers);
    if (init.body !== undefined && !headers.has("Content-Type")) {
        headers.set("Content-Type", "application/json");
    }
    if (options.auth !== false) {
        const token =
            typeof localStorage === "undefined"
                ? null
                : localStorage.getItem("token");
        if (token) {
            headers.set("Authorization", `Bearer ${token}`);
        }
    }

    // Callers pass paths with a leading slash; joining naively would give "//".
    const base = getApiUrl().replace(/\/+$/, "");
    const url = `${base}/${path.replace(/^\/+/, "")}`;
    const response = await fetch(url, {
        ...init,
        headers,
    });

    if (response.status === 204) {
        return undefined as T;
    }

    const raw = await response.text();
    let payload: unknown;
    if (raw) {
        try {
            payload = JSON.parse(raw);
        } catch {
            payload = undefined;
        }
    }

    if (!response.ok) {
        const body = payload as
            | { error?: unknown; details?: unknown }
            | undefined;
        const message =
            typeof body?.error === "string" ? body.error : response.statusText;
        const details = Array.isArray(body?.details)
            ? body.details.filter(
                  (item): item is string => typeof item === "string",
              )
            : [];
        throw new ApiError(response.status, message, details);
    }

    return payload as T;
}
