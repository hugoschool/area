import { Handle, type NodeProps, Position } from "@xyflow/react";
import { useTranslation } from "react-i18next";
import type { FlowNode } from "~/lib/workflow";

export default function ActionNode({ data, selected }: NodeProps<FlowNode>) {
    const { t } = useTranslation();

    return (
        <div
            className={`rounded border bg-white px-3 py-2 text-sm dark:bg-neutral-950 ${
                selected
                    ? "border-neutral-500"
                    : "border-neutral-300 dark:border-neutral-700"
            }`}
        >
            <span>
                {data.catalog.serviceName} · {t(data.catalog.nameKey)}
            </span>
            <Handle type="target" position={Position.Left} />
            <Handle type="source" position={Position.Right} />
        </div>
    );
}
