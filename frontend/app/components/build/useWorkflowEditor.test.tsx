import { act, renderHook } from "@testing-library/react";
import type { EdgeChangeset, NodeChangeset } from "@xyflow/react";
import {
    type DraftWorkflow,
    emptyDraft,
    type FlowEdge,
    type FlowNode,
    type WorkflowView,
} from "~/lib/workflow";
import { testIndex } from "~/test/fixtures";
import { useWorkflowEditor } from "./useWorkflowEditor";

function nodeChanges(
    changes: unknown[],
    applyTo?: (nodes: FlowNode[]) => FlowNode[],
): NodeChangeset<FlowNode> {
    return {
        isEmpty: () => changes.length === 0,
        toArray: () => changes,
        applyTo: (nodes: FlowNode[]) => (applyTo ? applyTo(nodes) : nodes),
    } as unknown as NodeChangeset<FlowNode>;
}

function edgeChanges(
    changes: unknown[],
    applyTo?: (edges: FlowEdge[]) => FlowEdge[],
): EdgeChangeset<FlowEdge> {
    return {
        isEmpty: () => changes.length === 0,
        toArray: () => changes,
        applyTo: (edges: FlowEdge[]) => (applyTo ? applyTo(edges) : edges),
    } as unknown as EdgeChangeset<FlowEdge>;
}

describe("useWorkflowEditor", () => {
    it("initializes from the draft and catalog", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );

        expect(result.current.draft).toEqual(emptyDraft());
        expect(result.current.nodes).toEqual([]);
        expect(result.current.edges).toEqual([]);
        expect(result.current.selected).toBeNull();
        expect(result.current.dirty).toBe(false);
        expect(result.current.hasErrors).toBe(true);
        expect(result.current.issues.map((issue) => issue.key)).toEqual([
            "build.errors.nameRequired",
            "build.errors.triggerRequired",
            "build.errors.reactionRequired",
        ]);
        expect(result.current.canAddTrigger).toBe(true);
        expect(result.current.canAddCondition).toBe(true);
        expect(result.current.toInput()).toEqual({
            name: "",
            enabled: true,
            nodes: [],
            edges: [],
        });
    });

    it("adds, selects, updates and removes nodes", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );

        act(() => {
            result.current.addNode("action", "webhook", "received");
        });
        expect(result.current.draft.nodes).toHaveLength(1);
        expect(result.current.draft.nodes[0].ref).toBe("trigger");
        expect(result.current.selected?.id).toBe("trigger");
        expect(result.current.dirty).toBe(true);
        expect(result.current.canAddTrigger).toBe(false);

        act(() => {
            result.current.addNode("action", "timer", "every");
            result.current.addNode("reaction", "missing", "thing");
        });
        expect(result.current.draft.nodes).toHaveLength(1);

        act(() => {
            result.current.addNode("condition", "core", "equals");
        });
        expect(result.current.draft.nodes[1].ref).toBe("node_2");
        expect(result.current.canAddCondition).toBe(false);

        act(() => {
            result.current.addNode("condition", "core", "equals");
        });
        expect(result.current.draft.nodes).toHaveLength(2);

        act(() => {
            result.current.addNode("reaction", "github", "create_issue", {
                x: 500,
                y: 120,
            });
        });
        expect(result.current.draft.nodes[2]).toMatchObject({
            ref: "node_3",
            position: { x: 500, y: 120 },
        });
        expect(result.current.selected?.id).toBe("node_3");

        act(() => {
            result.current.setName("My workflow");
            result.current.setEnabled(false);
            result.current.updateParam("node_3", "repo", "owner/repo");
            result.current.updateParam("node_3", "title", "Issue");
        });
        act(() => {
            result.current.onConnect({
                source: "trigger",
                target: "node_3",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.draft.name).toBe("My workflow");
        expect(result.current.draft.enabled).toBe(false);
        expect(result.current.draft.nodes[2].params).toMatchObject({
            repo: "owner/repo",
            title: "Issue",
        });

        act(() => {
            result.current.select("node_2");
        });
        expect(result.current.selected?.id).toBe("node_2");
        expect(
            result.current.nodes.find((node) => node.id === "node_2")?.selected,
        ).toBe(true);

        act(() => {
            result.current.select(null);
        });
        expect(result.current.selected).toBeNull();

        act(() => {
            result.current.removeNode("node_2");
        });
        expect(result.current.draft.nodes.map((node) => node.ref)).toEqual([
            "trigger",
            "node_3",
        ]);
        expect(
            result.current.issues.some((issue) => issue.level === "error"),
        ).toBe(false);
    });

    it("connects nodes, reports connection errors and reconnects edges", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );

        act(() => {
            result.current.addNode("action", "webhook", "received");
            result.current.addNode("reaction", "webhook", "request");
        });
        act(() => {
            result.current.onConnect({
                source: "trigger",
                target: "node_2",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.draft.edges).toEqual([
            { source: "trigger", target: "node_2" },
        ]);
        expect(result.current.edges[0].id).toBe("e-trigger-node_2-none");
        expect(result.current.connectionMessage).toBeNull();

        act(() => {
            result.current.onConnect({
                source: "trigger",
                target: "node_2",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.draft.edges).toHaveLength(1);
        expect(result.current.connectionMessage).toBe(
            "build.errors.connectionDuplicate",
        );

        act(() => {
            result.current.setServerDetails(["server issue"]);
            result.current.updateParam("node_2", "x", 1);
        });
        expect(result.current.serverDetails).toEqual([]);
        expect(result.current.connectionMessage).toBeNull();

        act(() => {
            result.current.addNode("reaction", "webhook", "request");
        });
        const oldEdge = result.current.edges[0];
        act(() => {
            result.current.onReconnect(oldEdge, {
                source: "trigger",
                target: "node_3",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.draft.edges).toEqual([
            { source: "trigger", target: "node_3" },
        ]);

        act(() => {
            result.current.onReconnect(oldEdge, {
                source: "missing",
                target: "node_3",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.connectionMessage).toBe(
            "build.errors.connectionUnknown",
        );
        expect(result.current.draft.edges).toEqual([
            { source: "trigger", target: "node_3" },
        ]);
    });

    it("handles condition branches when connecting", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        act(() => {
            result.current.addNode("action", "webhook", "received");
            result.current.addNode("condition", "core", "equals");
            result.current.addNode("reaction", "webhook", "request");
            result.current.addNode("reaction", "github", "create_issue");
        });

        act(() => {
            result.current.onConnect({
                source: "node_2",
                target: "node_3",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        expect(result.current.connectionMessage).toBe(
            "build.errors.connectionBranch",
        );

        act(() => {
            result.current.onConnect({
                source: "node_2",
                target: "node_3",
                sourceHandle: "true",
                targetHandle: null,
            });
            result.current.onConnect({
                source: "node_2",
                target: "node_4",
                sourceHandle: "false",
                targetHandle: null,
            });
        });
        expect(result.current.draft.edges).toEqual([
            { source: "node_2", target: "node_3", branch: "true" },
            { source: "node_2", target: "node_4", branch: "false" },
        ]);
    });

    it("applies node change sets", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        act(() => {
            result.current.addNode("action", "webhook", "received");
            result.current.addNode("reaction", "webhook", "request");
            result.current.onConnect({
                source: "trigger",
                target: "node_2",
                sourceHandle: null,
                targetHandle: null,
            });
        });
        const draftBefore = result.current.draft;

        act(() => {
            result.current.onNodesChange(nodeChanges([]));
        });
        expect(result.current.draft).toBe(draftBefore);

        const selectedNodes = result.current.nodes.map((node) => ({
            ...node,
            selected: node.id === "trigger",
        }));
        act(() => {
            result.current.onNodesChange(
                nodeChanges(
                    [{ type: "select", id: "trigger", selected: true }],
                    () => selectedNodes,
                ),
            );
        });
        expect(result.current.nodes).toEqual(selectedNodes);

        act(() => {
            result.current.onNodesChange(
                nodeChanges([
                    {
                        type: "position",
                        id: "trigger",
                        position: { x: 111, y: 222 },
                    },
                ]),
            );
        });
        expect(result.current.draft.nodes[0].position).toEqual({
            x: 111,
            y: 222,
        });

        act(() => {
            result.current.select("node_2");
            result.current.onNodesChange(
                nodeChanges([{ type: "remove", id: "node_2" }]),
            );
        });
        expect(result.current.draft.nodes.map((node) => node.ref)).toEqual([
            "trigger",
        ]);
        expect(result.current.draft.edges).toEqual([]);
        expect(result.current.selected).toBeNull();
    });

    it("applies edge change sets", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        act(() => {
            result.current.addNode("action", "webhook", "received");
            result.current.addNode("reaction", "webhook", "request");
            result.current.onConnect({
                source: "trigger",
                target: "node_2",
                sourceHandle: null,
                targetHandle: null,
            });
        });

        act(() => {
            result.current.onEdgesChange(edgeChanges([]));
        });
        expect(result.current.draft.edges).toHaveLength(1);

        const selectedEdges = result.current.edges.map((edge) => ({
            ...edge,
            selected: true,
        }));
        act(() => {
            result.current.onEdgesChange(
                edgeChanges(
                    [{ type: "select", id: "e-trigger-node_2-none" }],
                    () => selectedEdges,
                ),
            );
        });
        expect(result.current.edges).toEqual(selectedEdges);
        expect(result.current.draft.edges).toHaveLength(1);

        const edgeId = result.current.edges[0].id;
        act(() => {
            result.current.onEdgesChange(
                edgeChanges([{ type: "remove", id: edgeId }]),
            );
        });
        expect(result.current.draft.edges).toEqual([]);
        expect(result.current.edges).toEqual([]);
    });

    it("marks saved drafts and resets the editor", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        act(() => {
            result.current.addNode("action", "webhook", "received");
            result.current.addNode("reaction", "webhook", "request");
            result.current.select("trigger");
            result.current.setServerDetails(["details"]);
        });
        const view: WorkflowView = {
            id: 7,
            name: "Saved workflow",
            enabled: false,
            createdAt: "2025-01-01T00:00:00Z",
            updatedAt: "2025-01-02T00:00:00Z",
            nodes: [
                {
                    id: 11,
                    ref: "trigger",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                    params: {},
                    position: { x: 10, y: 20 },
                },
            ],
            edges: [],
        };

        act(() => {
            result.current.markSaved(view);
        });
        expect(result.current.draft).toMatchObject({
            id: 7,
            name: "Saved workflow",
            enabled: false,
        });
        expect(result.current.dirty).toBe(false);
        expect(result.current.serverDetails).toEqual([]);
        expect(result.current.selected?.id).toBe("trigger");

        const resetDraft: DraftWorkflow = {
            id: 8,
            name: "Reset",
            enabled: true,
            nodes: [],
            edges: [],
        };
        act(() => {
            result.current.reset(resetDraft);
        });
        expect(result.current.draft).toEqual(resetDraft);
        expect(result.current.dirty).toBe(false);
        expect(result.current.selected).toBeNull();
        expect(result.current.nodes).toEqual([]);
    });

    it("clears the selection when the saved workflow no longer has the node", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        act(() => {
            result.current.addNode("action", "webhook", "received");
        });
        act(() => {
            result.current.markSaved({
                id: 7,
                name: "Saved",
                enabled: true,
                createdAt: "2025-01-01T00:00:00Z",
                updatedAt: "2025-01-01T00:00:00Z",
                nodes: [],
                edges: [],
            });
        });
        expect(result.current.selected).toBeNull();
    });

    it("warns before unloading while there are unsaved changes", () => {
        const { result } = renderHook(() =>
            useWorkflowEditor(emptyDraft(), testIndex),
        );
        const initialEvent = new Event("beforeunload", { cancelable: true });
        window.dispatchEvent(initialEvent);
        expect(initialEvent.defaultPrevented).toBe(false);

        act(() => {
            result.current.setName("Dirty");
        });
        const dirtyEvent = new Event("beforeunload", { cancelable: true });
        window.dispatchEvent(dirtyEvent);
        expect(dirtyEvent.defaultPrevented).toBe(true);

        act(() => {
            result.current.reset(emptyDraft());
        });
        const cleanEvent = new Event("beforeunload", { cancelable: true });
        window.dispatchEvent(cleanEvent);
        expect(cleanEvent.defaultPrevented).toBe(false);
    });
});
