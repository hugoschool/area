import { Handle, type NodeProps, Position } from "@xyflow/react";
import { useTranslation } from "react-i18next";
import { capabilityNameKey, serviceNameKey } from "~/lib/catalog";
import type { FlowNode } from "~/lib/workflow";
import NodeOutputs from "./NodeOutputs";

export default function ReactionNode({ data, selected }: NodeProps<FlowNode>) {
    const { t } = useTranslation();
    const label = t(capabilityNameKey(data.capability), {
        defaultValue: data.capability.displayName,
    });
    const service = t(serviceNameKey(data.capability.service), {
        defaultValue: data.capability.service,
    });

    return (
        <div
            className={`rounded border bg-white px-3 py-2 text-sm dark:bg-neutral-950 ${
                selected
                    ? "border-sky-500"
                    : "border-sky-300 dark:border-sky-800"
            }`}
        >
            <div className="text-xs text-neutral-500">{service}</div>
            <div>{label}</div>
            <NodeOutputs capability={data.capability} />
            <Handle
                type="target"
                position={Position.Left}
                isConnectableStart={false}
                className="!bg-sky-500"
            />
            <Handle
                type="source"
                position={Position.Right}
                isConnectableEnd={false}
                className="!bg-sky-500"
            />
        </div>
    );
}
