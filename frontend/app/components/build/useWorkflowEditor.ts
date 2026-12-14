import type { Connection, EdgeChangeset, NodeChangeset } from "@xyflow/react";
import { useCallback, useEffect, useMemo, useReducer } from "react";
import { type CatalogIndex, findCapability } from "~/lib/catalog";
import {
    connectionError,
    createWorkflowNode,
    type DraftWorkflow,
    draftToFlow,
    draftToInput,
    edgeId,
    type FlowEdge,
    type FlowNode,
    type JsonValue,
    type NodeKind,
    validateDraft,
    viewToDraft,
    type WorkflowView,
} from "~/lib/workflow";

type EditorState = {
    index: CatalogIndex;
    draft: DraftWorkflow;
    nodes: FlowNode[];
    edges: FlowEdge[];
    selectedRef: string | null;
    dirty: boolean;
    serverDetails: string[];
    connectionMessage: string | null;
};

type EditorAction =
    | {
          type: "addNode";
          kind: NodeKind;
          service: string;
          name: string;
          position?: { x: number; y: number };
      }
    | { type: "removeNode"; ref: string }
    | {
          type: "updateParam";
          ref: string;
          key: string;
          value: JsonValue;
      }
    | { type: "setName"; name: string }
    | { type: "setEnabled"; enabled: boolean }
    | { type: "select"; ref: string | null }
    | { type: "nodesChange"; changes: NodeChangeset<FlowNode> }
    | { type: "edgesChange"; changes: EdgeChangeset<FlowEdge> }
    | { type: "connect"; connection: Connection }
    | { type: "reconnect"; oldEdge: FlowEdge; connection: Connection }
    | { type: "serverDetails"; details: string[] }
    | { type: "saved"; view: WorkflowView }
    | { type: "reset"; draft: DraftWorkflow };

function mergeFlowNodes(previous: FlowNode[], next: FlowNode[]): FlowNode[] {
    const byRef = new Map(previous.map((node) => [node.id, node]));
    return next.map((node) => {
        const old = byRef.get(node.id);
        return old ? { ...old, ...node } : node;
    });
}

function applyDraft(
    state: EditorState,
    draft: DraftWorkflow,
    selectedRef: string | null = state.selectedRef,
): EditorState {
    const flow = draftToFlow(draft, state.index, selectedRef);
    return {
        ...state,
        draft,
        nodes: mergeFlowNodes(state.nodes, flow.nodes),
        edges: flow.edges,
        selectedRef,
        serverDetails: [],
        connectionMessage: null,
    };
}

function initState(initial: DraftWorkflow, index: CatalogIndex): EditorState {
    const flow = draftToFlow(initial, index, null);
    return {
        index,
        draft: initial,
        nodes: flow.nodes,
        edges: flow.edges,
        selectedRef: null,
        dirty: false,
        serverDetails: [],
        connectionMessage: null,
    };
}

function reducer(state: EditorState, action: EditorAction): EditorState {
    switch (action.type) {
        case "addNode": {
            const capability = findCapability(
                state.index,
                action.kind,
                action.service,
                action.name,
            );
            if (!capability) return state;
            if (
                action.kind === "action" &&
                state.draft.nodes.some((node) => node.kind === "action")
            ) {
                return state;
            }
            if (
                action.kind === "condition" &&
                state.draft.nodes.some((node) => node.kind === "condition")
            ) {
                return state;
            }
            const node = createWorkflowNode(
                capability,
                state.draft.nodes,
                action.position,
            );
            const draft: DraftWorkflow = {
                ...state.draft,
                nodes: [...state.draft.nodes, node],
            };
            return {
                ...applyDraft(state, draft, node.ref),
                dirty: true,
            };
        }
        case "removeNode": {
            const draft: DraftWorkflow = {
                ...state.draft,
                nodes: state.draft.nodes.filter(
                    (node) => node.ref !== action.ref,
                ),
                edges: state.draft.edges.filter(
                    (edge) =>
                        edge.source !== action.ref &&
                        edge.target !== action.ref,
                ),
            };
            const selectedRef =
                state.selectedRef === action.ref ? null : state.selectedRef;
            return {
                ...applyDraft(state, draft, selectedRef),
                dirty: true,
            };
        }
        case "updateParam": {
            const draft: DraftWorkflow = {
                ...state.draft,
                nodes: state.draft.nodes.map((node) =>
                    node.ref === action.ref
                        ? {
                              ...node,
                              params: {
                                  ...node.params,
                                  [action.key]: action.value,
                              },
                          }
                        : node,
                ),
            };
            return {
                ...applyDraft(state, draft),
                dirty: true,
            };
        }
        case "setName":
            return {
                ...state,
                draft: { ...state.draft, name: action.name },
                dirty: true,
                serverDetails: [],
            };
        case "setEnabled":
            return {
                ...state,
                draft: { ...state.draft, enabled: action.enabled },
                dirty: true,
                serverDetails: [],
            };
        case "select":
            return {
                ...state,
                selectedRef: action.ref,
                nodes: state.nodes.map((node) => ({
                    ...node,
                    selected: node.id === action.ref,
                })),
            };
        case "nodesChange": {
            if (action.changes.isEmpty()) return state;
            const changes = action.changes.toArray();
            const removed = changes
                .filter((change) => change.type === "remove")
                .map((change) => change.id);
            const positions = new Map<string, { x: number; y: number }>();
            for (const change of changes) {
                if (change.type === "position" && change.position) {
                    positions.set(change.id, change.position);
                }
            }

            if (removed.length === 0 && positions.size === 0) {
                return {
                    ...state,
                    nodes: action.changes.applyTo(state.nodes),
                };
            }

            let draft = state.draft;
            if (removed.length > 0) {
                const removedSet = new Set(removed);
                draft = {
                    ...draft,
                    nodes: draft.nodes.filter(
                        (node) => !removedSet.has(node.ref),
                    ),
                    edges: draft.edges.filter(
                        (edge) =>
                            !removedSet.has(edge.source) &&
                            !removedSet.has(edge.target),
                    ),
                };
            }
            if (positions.size > 0) {
                draft = {
                    ...draft,
                    nodes: draft.nodes.map((node) => {
                        const position = positions.get(node.ref);
                        return position ? { ...node, position } : node;
                    }),
                };
            }

            const selectedRef =
                state.selectedRef && removed.includes(state.selectedRef)
                    ? null
                    : state.selectedRef;
            return {
                ...applyDraft(state, draft, selectedRef),
                dirty: true,
            };
        }
        case "edgesChange": {
            if (action.changes.isEmpty()) return state;
            const changes = action.changes.toArray();
            const removed = new Set(
                changes
                    .filter((change) => change.type === "remove")
                    .map((change) => change.id),
            );
            if (removed.size === 0) {
                return {
                    ...state,
                    edges: action.changes.applyTo(state.edges),
                };
            }
            const draft: DraftWorkflow = {
                ...state.draft,
                edges: state.draft.edges.filter(
                    (edge) => !removed.has(edgeId(edge)),
                ),
            };
            return {
                ...applyDraft(state, draft),
                dirty: true,
            };
        }
        case "connect": {
            const issue = connectionError(state.draft, action.connection);
            if (issue) {
                return { ...state, connectionMessage: issue };
            }
            const branch =
                action.connection.sourceHandle === "true" ||
                action.connection.sourceHandle === "false"
                    ? action.connection.sourceHandle
                    : undefined;
            const draft: DraftWorkflow = {
                ...state.draft,
                edges: [
                    ...state.draft.edges,
                    {
                        source: action.connection.source,
                        target: action.connection.target,
                        ...(branch ? { branch } : {}),
                    },
                ],
            };
            return {
                ...applyDraft(state, draft),
                dirty: true,
            };
        }
        case "reconnect": {
            const draftWithoutOld: DraftWorkflow = {
                ...state.draft,
                edges: state.draft.edges.filter(
                    (edge) => edgeId(edge) !== action.oldEdge.id,
                ),
            };
            const issue = connectionError(draftWithoutOld, action.connection);
            if (issue) {
                return { ...state, connectionMessage: issue };
            }
            const branch =
                action.connection.sourceHandle === "true" ||
                action.connection.sourceHandle === "false"
                    ? action.connection.sourceHandle
                    : undefined;
            const draft: DraftWorkflow = {
                ...draftWithoutOld,
                edges: [
                    ...draftWithoutOld.edges,
                    {
                        source: action.connection.source,
                        target: action.connection.target,
                        ...(branch ? { branch } : {}),
                    },
                ],
            };
            return {
                ...applyDraft(state, draft),
                dirty: true,
            };
        }
        case "serverDetails":
            return { ...state, serverDetails: action.details };
        case "saved": {
            const draft = viewToDraft(action.view);
            const selectedRef =
                state.selectedRef &&
                draft.nodes.some((node) => node.ref === state.selectedRef)
                    ? state.selectedRef
                    : null;
            const flow = draftToFlow(draft, state.index, selectedRef);
            return {
                ...state,
                draft,
                nodes: mergeFlowNodes(state.nodes, flow.nodes),
                edges: flow.edges,
                selectedRef,
                dirty: false,
                serverDetails: [],
                connectionMessage: null,
            };
        }
        case "reset": {
            const flow = draftToFlow(action.draft, state.index, null);
            return {
                ...state,
                draft: action.draft,
                nodes: flow.nodes,
                edges: flow.edges,
                selectedRef: null,
                dirty: false,
                serverDetails: [],
                connectionMessage: null,
            };
        }
        default:
            return state;
    }
}

export function useWorkflowEditor(initial: DraftWorkflow, index: CatalogIndex) {
    const [state, dispatch] = useReducer(reducer, undefined, () =>
        initState(initial, index),
    );

    const issues = useMemo(
        () => validateDraft(state.draft, state.index),
        [state.draft, state.index],
    );
    const hasErrors = issues.some((issue) => issue.level === "error");
    const selected = useMemo(
        () => state.nodes.find((node) => node.id === state.selectedRef) ?? null,
        [state.nodes, state.selectedRef],
    );

    const onNodesChange = useCallback(
        (changes: NodeChangeset<FlowNode>) =>
            dispatch({ type: "nodesChange", changes }),
        [],
    );
    const onEdgesChange = useCallback(
        (changes: EdgeChangeset<FlowEdge>) =>
            dispatch({ type: "edgesChange", changes }),
        [],
    );
    const onConnect = useCallback(
        (connection: Connection) => dispatch({ type: "connect", connection }),
        [],
    );
    const onReconnect = useCallback(
        (oldEdge: FlowEdge, connection: Connection) =>
            dispatch({ type: "reconnect", oldEdge, connection }),
        [],
    );

    useEffect(() => {
        if (!state.dirty) return;
        const handler = (event: BeforeUnloadEvent) => {
            event.preventDefault();
            event.returnValue = "";
        };
        window.addEventListener("beforeunload", handler);
        return () => window.removeEventListener("beforeunload", handler);
    }, [state.dirty]);

    return {
        draft: state.draft,
        nodes: state.nodes,
        edges: state.edges,
        selected,
        dirty: state.dirty,
        issues,
        hasErrors,
        serverDetails: state.serverDetails,
        connectionMessage: state.connectionMessage,
        canAddTrigger: !state.draft.nodes.some(
            (node) => node.kind === "action",
        ),
        canAddCondition: !state.draft.nodes.some(
            (node) => node.kind === "condition",
        ),
        onNodesChange,
        onEdgesChange,
        onConnect,
        onReconnect,
        addNode: (
            kind: NodeKind,
            service: string,
            name: string,
            position?: { x: number; y: number },
        ) => dispatch({ type: "addNode", kind, service, name, position }),
        removeNode: (ref: string) => dispatch({ type: "removeNode", ref }),
        updateParam: (ref: string, key: string, value: JsonValue) =>
            dispatch({ type: "updateParam", ref, key, value }),
        setName: (name: string) => dispatch({ type: "setName", name }),
        setEnabled: (enabled: boolean) =>
            dispatch({ type: "setEnabled", enabled }),
        select: (ref: string | null) => dispatch({ type: "select", ref }),
        setServerDetails: (details: string[]) =>
            dispatch({ type: "serverDetails", details }),
        markSaved: (view: WorkflowView) => dispatch({ type: "saved", view }),
        reset: (draft: DraftWorkflow) => dispatch({ type: "reset", draft }),
        toInput: () => draftToInput(state.draft),
    };
}
