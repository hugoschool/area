import { Handle, type NodeProps, Position } from "@xyflow/react";
import { useTranslation } from "react-i18next";
import { capabilityNameKey, serviceNameKey } from "~/lib/catalog";
import type { FlowNode } from "~/lib/workflow";
import NodeOutputs from "./NodeOutputs";

export default function TriggerNode({ data, selected }: NodeProps<FlowNode>) {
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
                    ? "border-emerald-500"
                    : "border-emerald-300 dark:border-emerald-800"
            }`}
        >
            <div className="text-xs text-neutral-500">{service}</div>
            <div>{label}</div>
            <NodeOutputs capability={data.capability} />
            <Handle
                type="source"
                position={Position.Right}
                isConnectableEnd={false}
                className="!bg-emerald-500"
            />
        </div>
    );
}
