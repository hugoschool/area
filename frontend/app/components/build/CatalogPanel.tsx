import type { DragEvent } from "react";
import { useTranslation } from "react-i18next";
import { CATALOG_DRAG_MIME, SERVICES } from "~/lib/catalog";

interface CatalogPanelProps {
    canAddTrigger: boolean;
    onAddTrigger: (catalogId: string) => void;
    onAddAction: (catalogId: string) => void;
    onClose: () => void;
}

function startCatalogDrag(
    event: DragEvent<HTMLButtonElement>,
    catalogId: string,
) {
    event.dataTransfer.setData(CATALOG_DRAG_MIME, catalogId);
    event.dataTransfer.setData("text/plain", catalogId);
    event.dataTransfer.effectAllowed = "copy";
}

export default function CatalogPanel({
    canAddTrigger,
    onAddTrigger,
    onAddAction,
    onClose,
}: CatalogPanelProps) {
    const { t } = useTranslation();

    return (
        <aside className="flex w-60 flex-col gap-4 overflow-y-auto border-r border-neutral-300 bg-white p-3 text-sm dark:border-neutral-700 dark:bg-neutral-950">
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
            {SERVICES.map((service) => (
                <section key={service.id} className="flex flex-col gap-1">
                    <h3 className="font-medium">{t(service.nameKey)}</h3>
                    {service.nodes.map((node) => {
                        const isTrigger = node.category === "trigger";
                        const disabled = isTrigger && !canAddTrigger;
                        return (
                            <button
                                key={node.id}
                                type="button"
                                draggable={!disabled}
                                disabled={disabled}
                                onDragStart={(event) => {
                                    if (disabled) {
                                        event.preventDefault();
                                        return;
                                    }
                                    startCatalogDrag(event, node.id);
                                }}
                                onClick={() =>
                                    isTrigger
                                        ? onAddTrigger(node.id)
                                        : onAddAction(node.id)
                                }
                                className="cursor-grab border border-neutral-300 px-2 py-1 text-left active:cursor-grabbing hover:border-neutral-500 disabled:cursor-not-allowed disabled:opacity-40 dark:border-neutral-700 dark:hover:border-neutral-500"
                            >
                                {t(node.nameKey)}
                            </button>
                        );
                    })}
                </section>
            ))}
            <p className="mt-auto text-xs text-neutral-500">
                {t("build.catalog.hint")}
            </p>
        </aside>
    );
}
