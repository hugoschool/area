export type CatalogCategory = "trigger" | "action";

/**
 * MIME type carried by catalog items while they are dragged onto the canvas.
 * A `text/plain` copy is also written for browsers that do not expose custom types.
 */
export const CATALOG_DRAG_MIME = "application/x-area-catalog";

export interface ServiceField {
    key: string;
    labelKey: string;
    type: "text" | "select" | "boolean";
    required: boolean;
    placeholder?: string;
    options?: { value: string; labelKey: string }[];
}

export interface CatalogNode {
    id: string;
    serviceId: string;
    serviceName: string;
    category: CatalogCategory;
    nameKey: string;
    descriptionKey: string;
    fields: ServiceField[];
    outputs: string[];
}

export interface Service {
    id: string;
    nameKey: string;
    nodes: CatalogNode[];
}

export const SERVICES: Service[] = [
    {
        id: "timer",
        nameKey: "build.services.timer",
        nodes: [
            {
                id: "timer.every",
                serviceId: "timer",
                serviceName: "Timer",
                category: "trigger",
                nameKey: "build.nodes.timer.every.name",
                descriptionKey: "build.nodes.timer.every.description",
                fields: [
                    {
                        key: "interval",
                        labelKey: "build.fields.interval",
                        type: "select",
                        required: true,
                        options: [
                            {
                                value: "minute",
                                labelKey: "build.fields.intervalOptions.minute",
                            },
                            {
                                value: "hour",
                                labelKey: "build.fields.intervalOptions.hour",
                            },
                            {
                                value: "day",
                                labelKey: "build.fields.intervalOptions.day",
                            },
                        ],
                    },
                ],
                outputs: ["interval"],
            },
        ],
    },
    {
        id: "github",
        nameKey: "build.services.github",
        nodes: [
            {
                id: "github.new_push",
                serviceId: "github",
                serviceName: "GitHub",
                category: "trigger",
                nameKey: "build.nodes.github.new_push.name",
                descriptionKey: "build.nodes.github.new_push.description",
                fields: [
                    {
                        key: "repo",
                        labelKey: "build.fields.repo",
                        type: "text",
                        required: true,
                        placeholder: "owner/repo",
                    },
                ],
                outputs: ["repo", "author", "title"],
            },
            {
                id: "github.create_issue",
                serviceId: "github",
                serviceName: "GitHub",
                category: "action",
                nameKey: "build.nodes.github.create_issue.name",
                descriptionKey: "build.nodes.github.create_issue.description",
                fields: [
                    {
                        key: "repo",
                        labelKey: "build.fields.repo",
                        type: "text",
                        required: true,
                        placeholder: "owner/repo",
                    },
                    {
                        key: "title",
                        labelKey: "build.fields.title",
                        type: "text",
                        required: true,
                        placeholder: "Use {{author}}",
                    },
                ],
                outputs: [],
            },
        ],
    },
    {
        id: "discord",
        nameKey: "build.services.discord",
        nodes: [
            {
                id: "discord.send_message",
                serviceId: "discord",
                serviceName: "Discord",
                category: "action",
                nameKey: "build.nodes.discord.send_message.name",
                descriptionKey: "build.nodes.discord.send_message.description",
                fields: [
                    {
                        key: "channel",
                        labelKey: "build.fields.channel",
                        type: "text",
                        required: true,
                        placeholder: "#general",
                    },
                    {
                        key: "message",
                        labelKey: "build.fields.message",
                        type: "text",
                        required: true,
                        placeholder: "New push by {{author}}",
                    },
                ],
                outputs: [],
            },
        ],
    },
    {
        id: "webhook",
        nameKey: "build.services.webhook",
        nodes: [
            {
                id: "webhook.received",
                serviceId: "webhook",
                serviceName: "Webhook",
                category: "trigger",
                nameKey: "build.nodes.webhook.received.name",
                descriptionKey: "build.nodes.webhook.received.description",
                fields: [],
                outputs: ["payload"],
            },
        ],
    },
];

export const CATALOG_NODES: CatalogNode[] = SERVICES.flatMap(
    (service) => service.nodes,
);

export function getCatalogNode(id: string): CatalogNode | undefined {
    return CATALOG_NODES.find((node) => node.id === id);
}
