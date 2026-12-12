import { getApiUrl } from "./common";

interface MeResponse {
    id: number;
    username: string;
    created_at: string;
}

export interface User {
    id: number;
    username: string;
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
    return {
        id: data.id,
        username: data.username,
        createdAt: new Date(data.created_at),
    };
}
