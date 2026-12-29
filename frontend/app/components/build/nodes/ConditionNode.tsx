import { Handle, type NodeProps, Position } from "@xyflow/react";
import { useTranslation } from "react-i18next";
import { capabilityNameKey, serviceNameKey } from "~/lib/catalog";
import type { FlowNode } from "~/lib/workflow";
import NodeOutputs from "./NodeOutputs";

export default function ConditionNode({ data, selected }: NodeProps<FlowNode>) {
    const { t } = useTranslation();
    const label = t(capabilityNameKey(data.capability), {
        defaultValue: data.capability.displayName,
    });
    const service = t(serviceNameKey(data.capability.service), {
        defaultValue: data.capability.service,
    });

    return (
        <div
            className={`min-w-40 rounded border bg-white px-3 py-2 text-sm dark:bg-neutral-950 ${
                selected
                    ? "border-amber-500"
                    : "border-amber-300 dark:border-amber-800"
            }`}
        >
            <div className="text-xs text-neutral-500">{service}</div>
            <div>{label}</div>
            <NodeOutputs capability={data.capability} />
            <div className="mt-1 flex justify-between text-[10px] font-medium text-neutral-500">
                <span />
                <span>true</span>
                <span>false</span>
            </div>
            <Handle
                type="target"
                position={Position.Left}
                isConnectableStart={false}
                className="!bg-amber-500"
            />
            <Handle
                id="true"
                type="source"
                position={Position.Right}
                isConnectableEnd={false}
                style={{ top: "55%" }}
                className="!bg-emerald-500"
            />
            <Handle
                id="false"
                type="source"
                position={Position.Right}
                isConnectableEnd={false}
                style={{ top: "82%" }}
                className="!bg-rose-500"
            />
        </div>
    );
}
