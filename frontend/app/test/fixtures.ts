import {
    buildCatalogIndex,
    type Catalog,
    type CatalogCapability,
} from "~/lib/catalog";

export const actionCapability: CatalogCapability = {
    kind: "action",
    service: "webhook",
    name: "received",
    displayName: "Incoming webhook",
    description: "Receives an HTTP request.",
    trigger: "webhook",
    params: [],
    publishes: [
        { key: "payload", type: "object" },
        { key: "title", type: "string" },
    ],
};

export const emailTriggerCapability: CatalogCapability = {
    kind: "action",
    service: "google",
    name: "email_received",
    displayName: "Email received",
    description: "Starts when a new email arrives.",
    trigger: "event",
    params: [],
    publishes: [
        {
            key: "subject",
            label: "Subject",
            type: "string",
            description: "Decoded subject.",
        },
        {
            key: "from",
            label: "From",
            type: "string",
            description: "Sender header.",
        },
        {
            key: "message",
            label: "Message",
            type: "object",
            description: "Normalized email object.",
        },
    ],
};

export const timerCapability: CatalogCapability = {
    kind: "action",
    service: "timer",
    name: "every",
    displayName: "Every interval",
    description: "Runs on a schedule.",
    trigger: "timer",
    params: [
        {
            key: "interval_seconds",
            label: "Interval",
            type: "number",
            required: true,
            default: 60,
            min: 10,
            max: 3600,
        },
    ],
    publishes: [{ key: "event", type: "object" }],
};

export const conditionCapability: CatalogCapability = {
    kind: "condition",
    service: "core",
    name: "equals",
    displayName: "Equals",
    description: "Checks equality.",
    params: [
        {
            key: "path",
            label: "Value path",
            type: "string",
            required: true,
        },
        {
            key: "value",
            label: "Value",
            type: "string",
            required: false,
        },
    ],
    publishes: [],
};

export const richReactionCapability: CatalogCapability = {
    kind: "reaction",
    service: "github",
    name: "create_issue",
    displayName: "Create issue",
    description: "Opens an issue.",
    params: [
        {
            key: "repo",
            label: "Repository",
            type: "string",
            required: true,
        },
        {
            key: "title",
            label: "Title",
            type: "string",
            required: true,
        },
        {
            key: "body",
            label: "Body",
            type: "text",
            required: false,
            description: "Issue body",
        },
        {
            key: "labels",
            label: "Labels",
            type: "json",
            required: false,
        },
        {
            key: "private",
            label: "Private",
            type: "boolean",
            required: false,
            default: false,
        },
        {
            key: "priority",
            label: "Priority",
            type: "select",
            required: false,
            options: [
                { value: "low", label: "Low" },
                { value: "high", label: "High" },
            ],
        },
        {
            key: "callback",
            label: "Callback",
            type: "url",
            required: false,
        },
        {
            key: "token",
            label: "Token",
            type: "string",
            required: false,
            secret: true,
        },
        {
            key: "retries",
            label: "Retries",
            type: "number",
            required: false,
            min: 1,
            max: 5,
        },
    ],
    publishes: [],
};

export const simpleReactionCapability: CatalogCapability = {
    kind: "reaction",
    service: "webhook",
    name: "request",
    displayName: "Send HTTP request",
    description: "Sends an HTTP request.",
    params: [],
    publishes: [],
};

export const testCatalog: Catalog = {
    version: 1,
    services: [
        {
            id: "webhook",
            name: "Webhook",
            description: "Incoming webhooks",
            auth: "none",
            configured: true,
            actions: [actionCapability],
            reactions: [simpleReactionCapability],
        },
        {
            id: "timer",
            name: "Timer",
            description: "Timed triggers",
            auth: "none",
            configured: true,
            actions: [timerCapability],
            reactions: [],
        },
        {
            id: "github",
            name: "GitHub",
            description: "GitHub integration",
            auth: "oauth2",
            configured: true,
            actions: [],
            reactions: [richReactionCapability],
        },
    ],
    conditions: [conditionCapability],
};

export const testIndex = buildCatalogIndex(testCatalog);
