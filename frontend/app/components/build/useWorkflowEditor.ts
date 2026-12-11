import type { Connection, EdgeChangeset, NodeChangeset } from "@xyflow/react";
import { useCallback, useEffect, useMemo, useReducer } from "react";
import type { DraftWorkflow, FlowEdge, FlowNode } from "~/lib/workflow";
import {
    createWorkflowNode,
    draftToWorkflow,
    nextNodePosition,
    validateWorkflow,
    workflowToFlow,
} from "~/lib/workflow";

type EditorState = {
    draft: DraftWorkflow;
    nodes: FlowNode[];
    edges: FlowEdge[];
    selectedId: string | null;
    dirty: boolean;
};

type EditorAction =
    | {
          type: "addTrigger";
          catalogId: string;
          position?: { x: number; y: number };
      }
    | {
          type: "addAction";
          catalogId: string;
          position?: { x: number; y: number };
      }
    | { type: "removeNode"; id: string }
    | { type: "updateParam"; id: string; key: string; value: string | boolean }
    | { type: "setName"; name: string }
    | { type: "setEnabled"; enabled: boolean }
    | { type: "select"; id: string | null }
    | { type: "nodesChange"; changes: NodeChangeset<FlowNode> }
    | { type: "edgesChange"; changes: EdgeChangeset<FlowEdge> }
    | { type: "connect"; connection: Connection }
    | { type: "saved"; draft: DraftWorkflow };

/** Rebuild the visual graph from the draft (single source of truth). */
function applyDraft(state: EditorState, draft: DraftWorkflow): EditorState {
    return { ...state, draft, ...workflowToFlow(draft) };
}

function reducer(state: EditorState, action: EditorAction): EditorState {
    switch (action.type) {
        case "addTrigger": {
            if (state.draft.trigger) return state;
            const trigger = createWorkflowNode(
                action.catalogId,
                action.position ?? nextNodePosition(0),
            );
            return {
                ...applyDraft(state, { ...state.draft, trigger }),
                dirty: true,
            };
        }
        case "addAction": {
            const node = createWorkflowNode(
                action.catalogId,
                action.position ??
                    nextNodePosition(
                        state.draft.actions.length +
                            (state.draft.trigger ? 1 : 0),
                    ),
            );
            const draft = {
                ...state.draft,
                actions: [...state.draft.actions, node],
            };
            return {
                ...applyDraft(state, draft),
                selectedId: node.id,
                dirty: true,
            };
        }
        case "removeNode": {
            const removingTrigger = state.draft.trigger?.id === action.id;
            const draft: DraftWorkflow = {
                ...state.draft,
                trigger: removingTrigger ? undefined : state.draft.trigger,
                actions: state.draft.actions.filter(
                    (item) => item.id !== action.id,
                ),
                connections: state.draft.connections.filter(
                    (c) => c.source !== action.id && c.target !== action.id,
                ),
            };
            return {
                ...applyDraft(state, draft),
                selectedId:
                    state.selectedId === action.id ? null : state.selectedId,
                dirty: true,
            };
        }
        case "updateParam": {
            const patch = (config: NonNullable<DraftWorkflow["trigger"]>) =>
                config.id === action.id
                    ? {
                          ...config,
                          params: {
                              ...config.params,
                              [action.key]: action.value,
                          },
                      }
                    : config;
            const draft: DraftWorkflow = {
                ...state.draft,
                trigger: state.draft.trigger
                    ? patch(state.draft.trigger)
                    : undefined,
                actions: state.draft.actions.map(patch),
            };
            // The params live in the draft; reflect them on the canvas node data.
            return applyDraft({ ...state, dirty: true }, draft);
        }
        case "setName":
            return {
                ...state,
                draft: { ...state.draft, name: action.name },
                dirty: true,
            };
        case "setEnabled":
            return {
                ...state,
                draft: { ...state.draft, enabled: action.enabled },
                dirty: true,
            };
        case "select":
            return { ...state, selectedId: action.id };
        case "nodesChange": {
            if (action.changes.isEmpty()) return state;
            const changes = action.changes.toArray();
            const removedIds = new Set(
                changes
                    .filter((change) => change.type === "remove")
                    .map((change) => change.id),
            );

            // Drag/resize: merge positions into the draft.
            const positions = new Map<string, { x: number; y: number }>();
            for (const change of changes) {
                if (change.type === "position" && change.position) {
                    positions.set(change.id, change.position);
                }
            }

            if (removedIds.size === 0 && positions.size === 0) {
                return { ...state, nodes: action.changes.applyTo(state.nodes) };
            }

            const withPosition = (
                config: NonNullable<DraftWorkflow["trigger"]>,
            ) => {
                const position = positions.get(config.id);
                return position ? { ...config, position } : config;
            };

            const trigger = state.draft.trigger;
            let nextTrigger: DraftWorkflow["trigger"] = trigger;
            if (trigger && removedIds.has(trigger.id)) {
                nextTrigger = undefined;
            } else if (trigger) {
                nextTrigger = withPosition(trigger);
            }

            const draft: DraftWorkflow = {
                ...state.draft,
                trigger: nextTrigger,
                actions: state.draft.actions
                    .filter((item) => !removedIds.has(item.id))
                    .map(withPosition),
                connections: state.draft.connections.filter(
                    (c) =>
                        !removedIds.has(c.source) && !removedIds.has(c.target),
                ),
            };

            const selectedId =
                state.selectedId && removedIds.has(state.selectedId)
                    ? null
                    : state.selectedId;

            return {
                ...applyDraft(state, draft),
                selectedId,
                dirty: true,
            };
        }
        case "edgesChange": {
            if (action.changes.isEmpty()) return state;
            const applied = action.changes.applyTo(state.edges);
            const connections = applied.map((edge) => ({
                source: edge.source,
                target: edge.target,
            }));
            return applyDraft(
                { ...state, dirty: true },
                { ...state.draft, connections },
            );
        }
        case "connect": {
            const { source, target } = action.connection;
            if (!source || !target || source === target) return state;
            const sourceNode = state.nodes.find((node) => node.id === source);
            const targetNode = state.nodes.find((node) => node.id === target);
            if (!sourceNode || !targetNode) return state;
            // Links must flow into an action, never back into the trigger.
            if (targetNode.type === "trigger") return state;
            const exists = state.draft.connections.some(
                (c) => c.source === source && c.target === target,
            );
            if (exists) return state;
            const draft: DraftWorkflow = {
                ...state.draft,
                connections: [...state.draft.connections, { source, target }],
            };
            return applyDraft({ ...state, dirty: true }, draft);
        }
        case "saved":
            return { ...state, draft: action.draft, dirty: false };
        default:
            return state;
    }
}

export function useWorkflowEditor(initial: DraftWorkflow) {
    const [state, dispatch] = useReducer(reducer, undefined, () => ({
        draft: initial,
        ...workflowToFlow(initial),
        selectedId: null,
        dirty: false,
    }));

    const issues = useMemo(() => validateWorkflow(state.draft), [state.draft]);
    const hasErrors = issues.some((issue) => issue.level === "error");

    const onNodesChange = useCallback((changes: NodeChangeset<FlowNode>) => {
        dispatch({ type: "nodesChange", changes });
    }, []);

    const onEdgesChange = useCallback((changes: EdgeChangeset<FlowEdge>) => {
        dispatch({ type: "edgesChange", changes });
    }, []);

    const onConnect = useCallback((connection: Connection) => {
        dispatch({ type: "connect", connection });
    }, []);

    useEffect(() => {
        if (!state.dirty) return;
        const handler = (event: BeforeUnloadEvent) => {
            event.preventDefault();
            event.returnValue = "";
        };
        window.addEventListener("beforeunload", handler);
        return () => window.removeEventListener("beforeunload", handler);
    }, [state.dirty]);

    const selected = useMemo(() => {
        if (!state.selectedId) return null;
        return state.nodes.find((node) => node.id === state.selectedId) ?? null;
    }, [state.nodes, state.selectedId]);

    const markSaved = useCallback((draft: DraftWorkflow) => {
        dispatch({ type: "saved", draft });
    }, []);

    return {
        draft: state.draft,
        nodes: state.nodes,
        edges: state.edges,
        selected,
        dirty: state.dirty,
        issues,
        hasErrors,
        onNodesChange,
        onEdgesChange,
        onConnect,
        addTrigger: (catalogId: string, position?: { x: number; y: number }) =>
            dispatch({ type: "addTrigger", catalogId, position }),
        addAction: (catalogId: string, position?: { x: number; y: number }) =>
            dispatch({ type: "addAction", catalogId, position }),
        removeNode: (id: string) => dispatch({ type: "removeNode", id }),
        updateParam: (id: string, key: string, value: string | boolean) =>
            dispatch({ type: "updateParam", id, key, value }),
        setName: (name: string) => dispatch({ type: "setName", name }),
        setEnabled: (enabled: boolean) =>
            dispatch({ type: "setEnabled", enabled }),
        select: (id: string | null) => dispatch({ type: "select", id }),
        markSaved,
        toWorkflow: () => draftToWorkflow(state.draft),
        canAddAction: true,
    };
}
