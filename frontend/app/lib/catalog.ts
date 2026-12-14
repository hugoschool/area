export type NodeKind = "action" | "condition" | "reaction";

export type JsonValue =
    | string
    | number
    | boolean
    | null
    | JsonValue[]
    | { [key: string]: JsonValue };

export type ParamType =
    | "string"
    | "text"
    | "number"
    | "boolean"
    | "select"
    | "url"
    | "json";

export interface CatalogParamOption {
    value: string;
    label: string;
}

export interface CatalogParam {
    key: string;
    label?: string;
    type: ParamType;
    required: boolean;
    default?: JsonValue;
    min?: number;
    max?: number;
    options?: CatalogParamOption[];
    description?: string;
    secret?: boolean;
}

export interface CatalogPublish {
    key: string;
    label?: string;
    type: string;
    description?: string;
}

export interface CatalogCapability {
    kind: NodeKind;
    service: string;
    name: string;
    displayName: string;
    description?: string;
    params: CatalogParam[];
    publishes: CatalogPublish[];
    requiresAccount?: boolean;
    trigger?: "webhook" | "timer";
}

export interface CatalogService {
    id: string;
    name: string;
    description: string;
    auth: "none" | "oauth2" | "api_key";
    configured: boolean;
    actions: CatalogCapability[];
    reactions: CatalogCapability[];
}

export interface Catalog {
    version: number;
    services: CatalogService[];
    conditions: CatalogCapability[];
}

export interface CatalogIndex {
    catalog: Catalog;
    services: CatalogService[];
    triggers: CatalogCapability[];
    reactions: CatalogCapability[];
    conditions: CatalogCapability[];
    byKey: Map<string, CatalogCapability>;
}

export const CATALOG_DRAG_MIME = "application/x-area-catalog";

export interface CatalogDragPayload {
    kind: NodeKind;
    service: string;
    name: string;
}

export function capabilityKey(
    kind: NodeKind,
    service: string,
    name: string,
): string {
    return `${kind}:${service}:${name}`;
}

export function buildCatalogIndex(catalog: Catalog): CatalogIndex {
    const triggers = catalog.services.flatMap((service) => service.actions);
    const reactions = catalog.services.flatMap((service) => service.reactions);
    const conditions = catalog.conditions;
    const byKey = new Map<string, CatalogCapability>();

    for (const capability of [...triggers, ...reactions, ...conditions]) {
        byKey.set(
            capabilityKey(capability.kind, capability.service, capability.name),
            capability,
        );
    }

    return {
        catalog,
        services: catalog.services,
        triggers,
        reactions,
        conditions,
        byKey,
    };
}

export function findCapability(
    index: CatalogIndex | null,
    kind: NodeKind,
    service: string,
    name: string,
): CatalogCapability | undefined {
    return index?.byKey.get(capabilityKey(kind, service, name));
}

export function serviceNameKey(serviceId: string): string {
    return `build.catalog.services.${serviceId}`;
}

export function capabilityNameKey(capability: CatalogCapability): string {
    return `build.catalog.capabilities.${capability.service}.${capability.name}.name`;
}

export function capabilityDescriptionKey(
    capability: CatalogCapability,
): string {
    return `build.catalog.capabilities.${capability.service}.${capability.name}.description`;
}

export function paramLabelKey(
    capability: CatalogCapability,
    param: CatalogParam,
): string {
    return `build.catalog.capabilities.${capability.service}.${capability.name}.params.${param.key}.label`;
}

export function paramOptionKey(
    capability: CatalogCapability,
    param: CatalogParam,
    value: string,
): string {
    return `build.catalog.capabilities.${capability.service}.${capability.name}.params.${param.key}.options.${value}`;
}

export function parseCatalogDragPayload(
    raw: string,
): CatalogDragPayload | null {
    try {
        const parsed = JSON.parse(raw) as Partial<CatalogDragPayload>;
        if (
            (parsed.kind === "action" ||
                parsed.kind === "condition" ||
                parsed.kind === "reaction") &&
            typeof parsed.service === "string" &&
            typeof parsed.name === "string" &&
            parsed.service !== "" &&
            parsed.name !== ""
        ) {
            return {
                kind: parsed.kind,
                service: parsed.service,
                name: parsed.name,
            };
        }
    } catch {
        // Ignore malformed drag data.
    }
    return null;
}
