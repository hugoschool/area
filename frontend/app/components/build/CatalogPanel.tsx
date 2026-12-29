import type { DragEvent } from "react";
import { useTranslation } from "react-i18next";
import {
    CATALOG_DRAG_MIME,
    type CatalogCapability,
    type CatalogDragPayload,
    type CatalogIndex,
    capabilityDescriptionKey,
    capabilityNameKey,
    type NodeKind,
    serviceNameKey,
} from "~/lib/catalog";

interface CatalogPanelProps {
    index: CatalogIndex;
    canAddTrigger: boolean;
    canAddCondition: boolean;
    onAdd: (kind: NodeKind, service: string, name: string) => void;
    onClose: () => void;
}

function startCatalogDrag(
    event: DragEvent<HTMLButtonElement>,
    capability: CatalogCapability,
) {
    const payload: CatalogDragPayload = {
        kind: capability.kind,
        service: capability.service,
        name: capability.name,
    };
    const raw = JSON.stringify(payload);
    event.dataTransfer.setData(CATALOG_DRAG_MIME, raw);
    event.dataTransfer.setData("text/plain", raw);
    event.dataTransfer.effectAllowed = "copy";
}

export default function CatalogPanel({
    index,
    canAddTrigger,
    canAddCondition,
    onAdd,
    onClose,
}: CatalogPanelProps) {
    const { t } = useTranslation();

    function renderCapability(capability: CatalogCapability) {
        const disabled =
            (capability.kind === "action" && !canAddTrigger) ||
            (capability.kind === "condition" && !canAddCondition);
        const name = t(capabilityNameKey(capability), {
            defaultValue: capability.displayName,
        });
        const description = t(capabilityDescriptionKey(capability), {
            defaultValue: capability.description ?? "",
        });
        return (
            <button
                key={`${capability.kind}:${capability.service}:${capability.name}`}
                type="button"
                draggable={!disabled}
                disabled={disabled}
                title={description || undefined}
                onDragStart={(event) => {
                    if (disabled) {
                        event.preventDefault();
                        return;
                    }
                    startCatalogDrag(event, capability);
                }}
                onClick={() =>
                    onAdd(capability.kind, capability.service, capability.name)
                }
                className="cursor-grab border border-neutral-300 px-2 py-1 text-left active:cursor-grabbing hover:border-neutral-500 disabled:cursor-not-allowed disabled:opacity-40 dark:border-neutral-700 dark:hover:border-neutral-500"
            >
                {name}
            </button>
        );
    }

    return (
        <aside
            id="editor-catalog"
            className="flex max-h-64 w-full shrink-0 flex-col gap-4 overflow-y-auto border-b border-neutral-300 bg-white p-3 text-sm dark:border-neutral-700 dark:bg-neutral-950 lg:max-h-none lg:min-h-0 lg:w-64 lg:border-b-0 lg:border-r"
        >
            <div className="flex items-center justify-between">
                <h2 className="font-medium">{t("build.catalog.title")}</h2>
                <button
                    type="button"
                    onClick={onClose}
                    className="text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("build.catalog.close")}
                </button>
            </div>

            <section className="flex flex-col gap-2">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-neutral-500">
                    {t("build.catalog.triggers")}
                </h3>
                {index.services
                    .filter((service) => service.actions.length > 0)
                    .map((service) => (
                        <div
                            key={`trigger-${service.id}`}
                            className="flex flex-col gap-1"
                        >
                            <h4 className="font-medium">
                                {t(serviceNameKey(service.id), {
                                    defaultValue: service.name,
                                })}
                            </h4>
                            {service.actions.map(renderCapability)}
                        </div>
                    ))}
            </section>

            <section className="flex flex-col gap-2">
                <h3 className="text-xs font-semibold uppercase tracking-wide text-neutral-500">
                    {t("build.catalog.reactions")}
                </h3>
                {index.services
                    .filter((service) => service.reactions.length > 0)
                    .map((service) => (
                        <div
                            key={`reaction-${service.id}`}
                            className="flex flex-col gap-1"
                        >
                            <h4 className="font-medium">
                                {t(serviceNameKey(service.id), {
                                    defaultValue: service.name,
                                })}
                            </h4>
                            {service.reactions.map(renderCapability)}
                        </div>
                    ))}
            </section>

            {index.conditions.length > 0 && (
                <section className="flex flex-col gap-2">
                    <h3 className="text-xs font-semibold uppercase tracking-wide text-neutral-500">
                        {t("build.catalog.conditions")}
                    </h3>
                    <div className="flex flex-col gap-1">
                        {index.conditions.map(renderCapability)}
                    </div>
                </section>
            )}

            <p className="mt-auto text-xs text-neutral-500">
                {t("build.catalog.hint")}
            </p>
        </aside>
    );
}
