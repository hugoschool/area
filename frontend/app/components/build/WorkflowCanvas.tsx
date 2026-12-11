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
import { CATALOG_DRAG_MIME, getCatalogNode } from "~/lib/catalog";
import type { FlowEdge, FlowNode } from "~/lib/workflow";
import ActionNode from "./nodes/ActionNode";
import TriggerNode from "./nodes/TriggerNode";

const nodeTypes = {
    trigger: TriggerNode,
    action: ActionNode,
};

interface WorkflowCanvasProps {
    nodes: FlowNode[];
    edges: FlowEdge[];
    onNodesChange: (changes: NodeChangeset<FlowNode>) => void;
    onEdgesChange: (changes: EdgeChangeset<FlowEdge>) => void;
    onConnect: (connection: Connection) => void;
    onSelect: (id: string | null) => void;
    onAddTrigger: (
        catalogId: string,
        position: { x: number; y: number },
    ) => void;
    onAddAction: (
        catalogId: string,
        position: { x: number; y: number },
    ) => void;
}

export default function WorkflowCanvas({
    nodes,
    edges,
    onNodesChange,
    onEdgesChange,
    onConnect,
    onSelect,
    onAddTrigger,
    onAddAction,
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

            const catalogId =
                event.dataTransfer.getData(CATALOG_DRAG_MIME) ||
                event.dataTransfer.getData("text/plain");
            if (!catalogId) return;

            const catalog = getCatalogNode(catalogId);
            const instance = instanceRef.current;
            if (!catalog || !instance) return;

            const position = instance.screenToFlowPosition({
                x: event.clientX,
                y: event.clientY,
            });
            if (catalog.category === "trigger") {
                onAddTrigger(catalogId, position);
            } else {
                onAddAction(catalogId, position);
            }
        },
        [onAddAction, onAddTrigger],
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
                proOptions={{ hideAttribution: true }}
            >
                <Background />
                <Controls />
            </ReactFlow>
        </div>
    );
}
