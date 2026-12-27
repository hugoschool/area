import type {
    Catalog,
    CatalogCapability,
    CatalogParam,
    CatalogPublish,
    CatalogService,
    JsonValue,
    NodeKind,
} from "~/lib/catalog";
import { request } from "./request";

const CACHE_KEY = "area.catalog";
const CACHE_SCHEMA = 1;

interface RawParam {
    key: string;
    label?: string;
    type: CatalogParam["type"];
    required: boolean;
    default?: unknown;
    min?: number;
    max?: number;
    options?: { value: string; label: string }[];
    description?: string;
    secret?: boolean;
}

interface RawPublish {
    key: string;
    label?: string;
    type: string;
    description?: string;
}

interface RawCapability {
    service: string;
    name: string;
    display_name: string;
    description?: string;
    params?: RawParam[];
    publishes?: RawPublish[];
    requires_account?: boolean;
    trigger?: "webhook" | "timer" | "rss" | "event";
}

interface RawService {
    id: string;
    name: string;
    description: string;
    auth: string;
    configured: boolean;
    actions?: RawCapability[];
    reactions?: RawCapability[];
}

interface RawCatalog {
    version: number;
    services?: RawService[];
    conditions?: RawCapability[];
}

interface CachedCatalog {
    schema: number;
    catalog: Catalog;
}

let memory: Catalog | null = null;
let inflight: Promise<Catalog> | null = null;

function mapParam(param: RawParam): CatalogParam {
    return {
        key: param.key,
        label: param.label,
        type: param.type,
        required: param.required,
        default:
            param.default === undefined
                ? undefined
                : (param.default as JsonValue),
        min: param.min,
        max: param.max,
        options: param.options,
        description: param.description,
        secret: param.secret,
    };
}

function mapPublish(publish: RawPublish): CatalogPublish {
    return {
        key: publish.key,
        label: publish.label,
        type: publish.type,
        description: publish.description,
    };
}

function mapCapability(kind: NodeKind, raw: RawCapability): CatalogCapability {
    return {
        kind,
        service: raw.service,
        name: raw.name,
        displayName: raw.display_name,
        description: raw.description,
        params: (raw.params ?? []).map(mapParam),
        publishes: (raw.publishes ?? []).map(mapPublish),
        requiresAccount: raw.requires_account,
        trigger: raw.trigger,
    };
}

function mapService(raw: RawService): CatalogService {
    return {
        id: raw.id,
        name: raw.name,
        description: raw.description,
        auth: raw.auth as CatalogService["auth"],
        configured: raw.configured,
        actions: (raw.actions ?? []).map((action) =>
            mapCapability("action", action),
        ),
        reactions: (raw.reactions ?? []).map((reaction) =>
            mapCapability("reaction", reaction),
        ),
    };
}

function mapCatalog(raw: RawCatalog): Catalog {
    return {
        version: raw.version,
        services: (raw.services ?? []).map(mapService),
        conditions: (raw.conditions ?? []).map((condition) =>
            mapCapability("condition", condition),
        ),
    };
}

function readCache(): Catalog | null {
    if (typeof localStorage === "undefined") return null;
    const raw = localStorage.getItem(CACHE_KEY);
    if (!raw) return null;
    try {
        const parsed = JSON.parse(raw) as CachedCatalog;
        if (
            parsed.schema !== CACHE_SCHEMA ||
            !parsed.catalog ||
            typeof parsed.catalog.version !== "number" ||
            !Array.isArray(parsed.catalog.services) ||
            !Array.isArray(parsed.catalog.conditions)
        ) {
            localStorage.removeItem(CACHE_KEY);
            return null;
        }
        return parsed.catalog;
    } catch {
        localStorage.removeItem(CACHE_KEY);
        return null;
    }
}

function writeCache(catalog: Catalog) {
    if (typeof localStorage === "undefined") return;
    try {
        const payload: CachedCatalog = {
            schema: CACHE_SCHEMA,
            catalog,
        };
        localStorage.setItem(CACHE_KEY, JSON.stringify(payload));
    } catch {
        // Storage can be unavailable or full; the in-memory copy still works.
    }
}

async function refreshCatalog(): Promise<Catalog> {
    if (inflight) return inflight;
    inflight = request<RawCatalog>("/catalog", {}, { auth: false })
        .then((raw) => {
            const catalog = mapCatalog(raw);
            memory = catalog;
            writeCache(catalog);
            return catalog;
        })
        .finally(() => {
            inflight = null;
        });
    return inflight;
}

/**
 * Fetches the capability catalog and caches it in memory and localStorage.
 * Falls back to the cached copy if the request fails; `force` bypasses the
 * in-memory copy for the retry button.
 */
export async function getCatalog(force = false): Promise<Catalog> {
    if (!force && memory) {
        return memory;
    }

    try {
        return await refreshCatalog();
    } catch (error) {
        const cached = memory ?? readCache();
        if (cached) {
            memory = cached;
            return cached;
        }
        throw error;
    }
}
