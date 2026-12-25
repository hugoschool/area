import { getApiUrl } from "./common";

export type UserRole = "user" | "admin";

interface MeResponse {
    id: number;
    username: string;
    role?: string;
    created_at: string;
}

export interface User {
    id: number;
    username: string;
    role?: UserRole;
    createdAt: Date;
}

export class UserError extends Error {
    // HTTP status code
    status: number;

    constructor(status: number) {
        super(`user request failed with status ${status}`);
        this.status = status;
    }
}

export async function getCurrentUser(token: string): Promise<User> {
    const res = await fetch(`${getApiUrl()}/users/me`, {
        headers: { Authorization: `Bearer ${token}` },
    });
    if (!res.ok) {
        throw new UserError(res.status);
    }

    const data = (await res.json()) as MeResponse;
    const role: UserRole | undefined =
        data.role === "admin" || data.role === "user" ? data.role : undefined;
    return {
        id: data.id,
        username: data.username,
        ...(role ? { role } : {}),
        createdAt: new Date(data.created_at),
    };
}
