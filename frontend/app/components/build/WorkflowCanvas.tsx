import {
    Background,
    type Connection,
    Controls,
    type EdgeChangeset,
    type NodeChangeset,
    ReactFlow,
    type ReactFlowInstance,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { type DragEvent, useCallback, useRef, useState } from "react";
import {
    CATALOG_DRAG_MIME,
    type NodeKind,
    parseCatalogDragPayload,
} from "~/lib/catalog";
import type { FlowEdge, FlowNode } from "~/lib/workflow";
import ConditionNode from "./nodes/ConditionNode";
import ReactionNode from "./nodes/ReactionNode";
import TriggerNode from "./nodes/TriggerNode";

const nodeTypes = {
    trigger: TriggerNode,
    condition: ConditionNode,
    reaction: ReactionNode,
};

interface WorkflowCanvasProps {
    nodes: FlowNode[];
    edges: FlowEdge[];
    onNodesChange: (changes: NodeChangeset<FlowNode>) => void;
    onEdgesChange: (changes: EdgeChangeset<FlowEdge>) => void;
    onConnect: (connection: Connection) => void;
    onReconnect: (oldEdge: FlowEdge, connection: Connection) => void;
    onSelect: (ref: string | null) => void;
    onAddNode: (
        kind: NodeKind,
        service: string,
        name: string,
        position: { x: number; y: number },
    ) => void;
}

export default function WorkflowCanvas({
    nodes,
    edges,
    onNodesChange,
    onEdgesChange,
    onConnect,
    onReconnect,
    onSelect,
    onAddNode,
}: WorkflowCanvasProps) {
    const instanceRef = useRef<ReactFlowInstance<FlowNode, FlowEdge> | null>(
        null,
    );
    const [dragActive, setDragActive] = useState(false);

    const handleNodeClick = useCallback(
        (_: React.MouseEvent, node: FlowNode) => {
            onSelect(node.id);
        },
        [onSelect],
    );

    const handleDragOver = useCallback((event: DragEvent<HTMLDivElement>) => {
        const types = event.dataTransfer.types;
        if (
            !types.includes(CATALOG_DRAG_MIME) &&
            !types.includes("text/plain")
        ) {
            return;
        }
        event.preventDefault();
        event.dataTransfer.dropEffect = "copy";
        setDragActive(true);
    }, []);

    const handleDragLeave = useCallback((event: DragEvent<HTMLDivElement>) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) {
            return;
        }
        setDragActive(false);
    }, []);

    const handleDrop = useCallback(
        (event: DragEvent<HTMLDivElement>) => {
            event.preventDefault();
            setDragActive(false);

            const raw =
                event.dataTransfer.getData(CATALOG_DRAG_MIME) ||
                event.dataTransfer.getData("text/plain");
            const payload = parseCatalogDragPayload(raw);
            const instance = instanceRef.current;
            if (!payload || !instance) return;

            const position = instance.screenToFlowPosition({
                x: event.clientX,
                y: event.clientY,
            });
            onAddNode(payload.kind, payload.service, payload.name, position);
        },
        [onAddNode],
    );

    return (
        <div className="h-full w-full">
            <ReactFlow
                className={`h-full w-full ${
                    dragActive ? "ring-2 ring-emerald-500/50 ring-inset" : ""
                }`}
                nodes={nodes}
                edges={edges}
                nodeTypes={nodeTypes}
                onNodesChange={onNodesChange}
                onEdgesChange={onEdgesChange}
                onConnect={onConnect}
                onReconnect={onReconnect}
                isValidConnection={() => true}
                onNodeClick={handleNodeClick}
                onPaneClick={() => onSelect(null)}
                onDragOver={handleDragOver}
                onDragLeave={handleDragLeave}
                onDrop={handleDrop}
                onInit={(instance) => {
                    instanceRef.current = instance;
                }}
                nodesConnectable
                elementsSelectable
                edgesReconnectable
                deleteKeyCode={["Backspace", "Delete"]}
                fitView
            >
                <Background />
                <Controls />
            </ReactFlow>
        </div>
    );
}
