import type { Workflow } from "~/lib/workflow";

const STORAGE_KEY = "area.workflows";

export class WorkflowError extends Error {
    // HTTP status code, mirrors the eventual REST client
    status: number;

    constructor(status: number, message?: string) {
        super(message ?? `workflow request failed with status ${status}`);
        this.status = status;
    }
}

function readAll(): Workflow[] {
    if (typeof localStorage === "undefined") return [];
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    try {
        const parsed = JSON.parse(raw);
        return Array.isArray(parsed) ? (parsed as Workflow[]) : [];
    } catch {
        localStorage.removeItem(STORAGE_KEY);
        return [];
    }
}

function writeAll(workflows: Workflow[]): void {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(workflows));
}

// TODO(backend): replace localStorage with fetch using API_URL + Bearer token
// GET    /workflows          -> Workflow[]
// GET    /workflows/:id      -> Workflow | 404
// POST   /workflows          -> Workflow (201)
// PUT    /workflows/:id      -> Workflow | 404
// DELETE /workflows/:id      -> 204 | 404
export async function listWorkflows(): Promise<Workflow[]> {
    return readAll();
}

export async function getWorkflow(id: string): Promise<Workflow> {
    const workflow = readAll().find((item) => item.id === id);
    if (!workflow) {
        throw new WorkflowError(404);
    }
    return workflow;
}

export async function saveWorkflow(workflow: Workflow): Promise<Workflow> {
    const now = new Date().toISOString();
    const all = readAll();
    const index = all.findIndex((item) => item.id === workflow.id);
    const saved: Workflow = {
        ...workflow,
        createdAt: index >= 0 ? all[index].createdAt : now,
        updatedAt: now,
    };
    if (index >= 0) {
        all[index] = saved;
    } else {
        all.push(saved);
    }
    writeAll(all);
    return saved;
}

export async function deleteWorkflow(id: string): Promise<void> {
    const all = readAll();
    const index = all.findIndex((item) => item.id === id);
    if (index < 0) {
        throw new WorkflowError(404);
    }
    all.splice(index, 1);
    writeAll(all);
}
