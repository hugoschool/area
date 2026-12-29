import { useTranslation } from "react-i18next";
import type { CatalogCapability } from "~/lib/catalog";

export default function NodeOutputs({
    capability,
}: {
    capability: CatalogCapability;
}) {
    const { t } = useTranslation();
    if (capability.publishes.length === 0) {
        return null;
    }

    const shown = capability.publishes.slice(0, 3).map((item) => item.key);
    const remaining = capability.publishes.length - shown.length;
    const keys =
        remaining > 0 ? `${shown.join(", ")} +${remaining}` : shown.join(", ");

    return (
        <div
            title={capability.publishes.map((item) => item.key).join(", ")}
            className="mt-1 max-w-56 truncate text-[10px] leading-tight text-neutral-500"
        >
            {t("build.outputs.nodeSummary", { keys })}
        </div>
    );
}
