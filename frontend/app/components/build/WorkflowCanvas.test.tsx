import { act, fireEvent, render, screen } from "@testing-library/react";
import { CATALOG_DRAG_MIME } from "~/lib/catalog";
import type { FlowEdge, FlowNode } from "~/lib/workflow";
import { draftToFlow } from "~/lib/workflow";
import { testIndex } from "~/test/fixtures";
import WorkflowCanvas from "./WorkflowCanvas";

interface CapturedProps {
    className?: string;
    nodes: FlowNode[];
    edges: FlowEdge[];
    onNodeClick?: (event: unknown, node: FlowNode) => void;
    onPaneClick?: () => void;
    onInit?: (instance: {
        screenToFlowPosition: (position: { x: number; y: number }) => {
            x: number;
            y: number;
        };
    }) => void;
    onDragOver?: (event: React.DragEvent<HTMLDivElement>) => void;
    onDragLeave?: (event: React.DragEvent<HTMLDivElement>) => void;
    onDrop?: (event: React.DragEvent<HTMLDivElement>) => void;
}

const captured = vi.hoisted(() => ({
    props: null as CapturedProps | null,
}));

vi.mock("@xyflow/react", async () => {
    const React = await import("react");
    return {
        ReactFlow: (props: CapturedProps) => {
            captured.props = props;
            return React.createElement("div", {
                "data-testid": "react-flow",
                className: props.className,
                onDragOver: props.onDragOver,
                onDragLeave: props.onDragLeave,
                onDrop: props.onDrop,
                onClick: props.onPaneClick,
            });
        },
        Background: () => null,
        Controls: () => null,
        Handle: () => null,
        Position: { Left: "left", Right: "right" },
    };
});

describe("WorkflowCanvas", () => {
    const draft = {
        id: null,
        name: "Test",
        enabled: true,
        nodes: [
            {
                ref: "trigger",
                kind: "action" as const,
                service: "webhook",
                name: "received",
                params: {},
                position: { x: 80, y: 80 },
            },
            {
                ref: "node_2",
                kind: "reaction" as const,
                service: "webhook",
                name: "request",
                params: {},
                position: { x: 400, y: 80 },
            },
        ],
        edges: [{ source: "trigger", target: "node_2" }],
    };
    const flow = draftToFlow(draft, testIndex);

    function renderCanvas() {
        const callbacks = {
            onNodesChange: vi.fn(),
            onEdgesChange: vi.fn(),
            onConnect: vi.fn(),
            onReconnect: vi.fn(),
            onSelect: vi.fn(),
            onAddNode: vi.fn(),
        };
        render(
            <WorkflowCanvas
                nodes={flow.nodes}
                edges={flow.edges}
                {...callbacks}
            />,
        );
        return callbacks;
    }

    it("passes nodes and edges to React Flow and selects nodes", () => {
        const callbacks = renderCanvas();
        expect(captured.props?.nodes).toBe(flow.nodes);
        expect(captured.props?.edges).toBe(flow.edges);
        expect(callbacks.onSelect).not.toHaveBeenCalled();

        act(() => {
            captured.props?.onNodeClick?.(
                new MouseEvent("click"),
                flow.nodes[1],
            );
        });
        expect(callbacks.onSelect).toHaveBeenCalledWith("node_2");
        expect(callbacks.onSelect).toHaveBeenLastCalledWith("node_2");
    });

    it("clears selection when the pane is clicked", () => {
        const callbacks = renderCanvas();
        fireEvent.click(screen.getByTestId("react-flow"));
        expect(callbacks.onSelect).toHaveBeenCalledWith(null);
    });

    it("highlights the canvas during a compatible drag and clears it on leave", () => {
        renderCanvas();
        const canvas = screen.getByTestId("react-flow");
        const dataTransfer = {
            types: [CATALOG_DRAG_MIME],
            dropEffect: "",
        };
        fireEvent.dragOver(canvas, { dataTransfer });
        expect(canvas).toHaveClass("ring-2");
        expect(dataTransfer.dropEffect).toBe("copy");

        act(() => {
            captured.props?.onDragLeave?.({
                currentTarget: canvas,
                relatedTarget: canvas,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });
        expect(canvas).toHaveClass("ring-2");

        act(() => {
            captured.props?.onDragLeave?.({
                currentTarget: canvas,
                relatedTarget: document.body,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });
        expect(canvas).not.toHaveClass("ring-2");
    });

    it("ignores unrelated drags", () => {
        renderCanvas();
        const canvas = screen.getByTestId("react-flow");
        const dataTransfer = {
            types: ["text/html"],
            dropEffect: "",
        };
        fireEvent.dragOver(canvas, { dataTransfer });
        expect(canvas).not.toHaveClass("ring-2");
        expect(dataTransfer.dropEffect).toBe("");
    });

    it("drops catalog items at the converted flow position", () => {
        const callbacks = renderCanvas();
        const screenToFlowPosition = vi.fn(() => ({ x: 12, y: 34 }));
        act(() => {
            captured.props?.onInit?.({ screenToFlowPosition });
        });
        const payload = JSON.stringify({
            kind: "reaction",
            service: "github",
            name: "create_issue",
        });
        const dataTransfer = {
            types: [CATALOG_DRAG_MIME],
            dropEffect: "",
            getData: (type: string) =>
                type === CATALOG_DRAG_MIME ? payload : "",
        };
        const preventDefault = vi.fn();

        act(() => {
            captured.props?.onDrop?.({
                preventDefault,
                dataTransfer,
                clientX: 100,
                clientY: 200,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });

        expect(preventDefault).toHaveBeenCalledOnce();
        expect(screenToFlowPosition).toHaveBeenCalledWith({ x: 100, y: 200 });
        expect(callbacks.onAddNode).toHaveBeenCalledWith(
            "reaction",
            "github",
            "create_issue",
            { x: 12, y: 34 },
        );
        expect(screen.getByTestId("react-flow")).not.toHaveClass("ring-2");
    });

    it("falls back to text/plain drag data", () => {
        const callbacks = renderCanvas();
        const screenToFlowPosition = vi.fn(() => ({ x: 0, y: 0 }));
        act(() => {
            captured.props?.onInit?.({ screenToFlowPosition });
        });
        const payload = JSON.stringify({
            kind: "condition",
            service: "core",
            name: "equals",
        });

        act(() => {
            captured.props?.onDrop?.({
                preventDefault: vi.fn(),
                dataTransfer: {
                    types: ["text/plain"],
                    getData: (type: string) =>
                        type === "text/plain" ? payload : "",
                },
                clientX: 0,
                clientY: 0,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });

        expect(callbacks.onAddNode).toHaveBeenCalledWith(
            "condition",
            "core",
            "equals",
            { x: 0, y: 0 },
        );
    });

    it("ignores invalid payloads and drops before initialization", () => {
        const callbacks = renderCanvas();
        const dataTransfer = {
            types: [CATALOG_DRAG_MIME],
            getData: () => "not json",
        };
        act(() => {
            captured.props?.onDrop?.({
                preventDefault: vi.fn(),
                dataTransfer,
                clientX: 0,
                clientY: 0,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });
        expect(callbacks.onAddNode).not.toHaveBeenCalled();

        act(() => {
            captured.props?.onInit?.({
                screenToFlowPosition: () => ({ x: 0, y: 0 }),
            });
        });
        act(() => {
            captured.props?.onDrop?.({
                preventDefault: vi.fn(),
                dataTransfer,
                clientX: 0,
                clientY: 0,
            } as unknown as React.DragEvent<HTMLDivElement>);
        });
        expect(callbacks.onAddNode).not.toHaveBeenCalled();
    });
});
