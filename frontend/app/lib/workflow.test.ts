import type { Connection, Edge } from "@xyflow/react";
import {
    actionCapability,
    richReactionCapability,
    simpleReactionCapability,
    testIndex,
} from "~/test/fixtures";
import { capabilityNameKey, paramLabelKey } from "./catalog";
import {
    branchOfEdge,
    connectionError,
    createWorkflowNode,
    type DraftWorkflow,
    defaultParams,
    draftToFlow,
    draftToInput,
    edgeId,
    emptyDraft,
    flowToDraft,
    NODE_HORIZONTAL_GAP,
    NODE_VERTICAL_GAP,
    nextNodePosition,
    nextNodeRef,
    nodeByRef,
    triggerNode,
    validateDraft,
    viewToDraft,
    type WorkflowNode,
    type WorkflowView,
} from "./workflow";

function makeNode(overrides: Partial<WorkflowNode> = {}): WorkflowNode {
    return {
        ref: "trigger",
        kind: "action",
        service: "webhook",
        name: "received",
        params: {},
        position: { x: 80, y: 80 },
        ...overrides,
    };
}

function validDraft(): DraftWorkflow {
    return {
        id: null,
        name: "My workflow",
        enabled: true,
        nodes: [
            makeNode(),
            makeNode({
                ref: "node_2",
                kind: "reaction",
                service: "github",
                name: "create_issue",
                params: { repo: "owner/repo", title: "New issue" },
                position: { x: 400, y: 80 },
            }),
        ],
        edges: [{ source: "trigger", target: "node_2" }],
    };
}

function issueKeys(draft: DraftWorkflow) {
    return validateDraft(draft, testIndex).map((issue) => issue.key);
}

describe("workflow draft helpers", () => {
    it("creates an empty draft", () => {
        expect(emptyDraft()).toEqual({
            id: null,
            name: "",
            enabled: true,
            nodes: [],
            edges: [],
        });
    });

    it("finds trigger and nodes by ref", () => {
        const draft = validDraft();
        expect(triggerNode(draft)).toBe(draft.nodes[0]);
        expect(nodeByRef(draft, "node_2")).toBe(draft.nodes[1]);
        expect(nodeByRef(draft, "missing")).toBeUndefined();
        expect(
            triggerNode({ ...draft, nodes: [draft.nodes[1]] }),
        ).toBeUndefined();
    });

    it("computes grid positions and node refs", () => {
        expect(nextNodePosition(0)).toEqual({ x: 80, y: 80 });
        expect(nextNodePosition(1)).toEqual({
            x: 80,
            y: 80 + NODE_VERTICAL_GAP,
        });
        expect(nextNodePosition(3)).toEqual({
            x: 80 + NODE_HORIZONTAL_GAP,
            y: 80,
        });
        expect(nextNodePosition(5)).toEqual({
            x: 80 + NODE_HORIZONTAL_GAP,
            y: 80 + 2 * NODE_VERTICAL_GAP,
        });

        expect(nextNodeRef([])).toBe("node_2");
        expect(
            nextNodeRef([
                makeNode({ ref: "trigger" }),
                makeNode({ ref: "node_2" }),
                makeNode({ ref: "node_9" }),
                makeNode({ ref: "custom" }),
            ]),
        ).toBe("node_10");
    });

    it("builds default params and clones defaults", () => {
        const defaultOptions = ["a", "b"];
        const capability = {
            ...richReactionCapability,
            params: [
                ...richReactionCapability.params,
                {
                    key: "options",
                    type: "json" as const,
                    required: false,
                    default: defaultOptions,
                },
                {
                    key: "fallbackText",
                    type: "text" as const,
                    required: false,
                },
            ],
        };

        const params = defaultParams(capability);
        expect(params).toEqual({
            repo: "",
            title: "",
            body: "",
            private: false,
            priority: "",
            callback: "",
            token: "",
            options: ["a", "b"],
            fallbackText: "",
        });
        expect(params.options).not.toBe(defaultOptions);
        expect(defaultParams(simpleReactionCapability)).toEqual({});
    });

    it("creates workflow nodes", () => {
        const trigger = createWorkflowNode(actionCapability, []);
        expect(trigger).toEqual({
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: {},
            position: { x: 80, y: 80 },
        });

        const reaction = createWorkflowNode(
            richReactionCapability,
            [trigger, makeNode({ ref: "node_2" })],
            { x: 10, y: 20 },
        );
        expect(reaction.ref).toBe("node_3");
        expect(reaction.position).toEqual({ x: 10, y: 20 });
        expect(reaction.params).toMatchObject({
            repo: "",
            title: "",
            private: false,
        });
    });

    it("computes edge ids and branch values", () => {
        expect(edgeId({ source: "a", target: "b" })).toBe("e-a-b-none");
        expect(edgeId({ source: "a", target: "b", branch: "true" })).toBe(
            "e-a-b-true",
        );
        expect(
            branchOfEdge({ data: { branch: "false" } } as unknown as Edge),
        ).toBe("false");
        expect(branchOfEdge({ sourceHandle: "true" } as unknown as Edge)).toBe(
            "true",
        );
        expect(
            branchOfEdge({ sourceHandle: "foo" } as unknown as Edge),
        ).toBeUndefined();
        expect(branchOfEdge({} as unknown as Edge)).toBeUndefined();
    });
});

describe("catalog draft conversions", () => {
    it("converts drafts to flow nodes and edges", () => {
        const draft: DraftWorkflow = {
            ...validDraft(),
            nodes: [
                makeNode({ accountId: 12 }),
                makeNode({
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                    position: { x: 400, y: 80 },
                    accountId: 34,
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "unknown",
                    name: "thing",
                    params: { x: 1 },
                    position: { x: 700, y: 80 },
                }),
            ],
            edges: [
                { source: "trigger", target: "node_2", branch: "true" },
                { source: "trigger", target: "node_3" },
            ],
        };

        const flow = draftToFlow(draft, testIndex, "node_2");
        expect(flow.nodes).toHaveLength(3);
        expect(flow.nodes[0]).toMatchObject({
            id: "trigger",
            type: "trigger",
            selected: false,
            data: { capability: actionCapability, params: {}, accountId: 12 },
        });
        expect(flow.nodes[1]).toMatchObject({
            id: "node_2",
            type: "reaction",
            selected: true,
            data: {
                capability: richReactionCapability,
                accountId: 34,
            },
        });
        expect(flow.nodes[2].data.capability).toEqual({
            kind: "reaction",
            service: "unknown",
            name: "thing",
            displayName: "unknown/thing",
            params: [],
            publishes: [],
        });
        expect(flow.nodes[2].data).not.toHaveProperty("accountId");

        expect(flow.edges[0]).toMatchObject({
            id: "e-trigger-node_2-true",
            source: "trigger",
            target: "node_2",
            sourceHandle: "true",
            label: "true",
            data: { branch: "true" },
            type: "smoothstep",
        });
        expect(flow.edges[1]).toMatchObject({
            id: "e-trigger-node_3-none",
            sourceHandle: undefined,
            label: undefined,
            data: { branch: undefined },
        });
    });

    it("converts flow nodes and edges back into a draft", () => {
        const base = validDraft();
        const draft: DraftWorkflow = {
            ...base,
            nodes: [
                makeNode({ accountId: 12 }),
                makeNode({
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                }),
            ],
            edges: [{ source: "trigger", target: "node_2", branch: "true" }],
        };
        const flow = draftToFlow(draft, testIndex);
        const extraEdge = {
            id: "extra",
            source: "trigger",
            target: "node_2",
            sourceHandle: "true",
        } as Edge;
        const missingEdge = {
            id: "missing",
            source: "trigger",
            target: "missing",
        } as Edge;

        const result = flowToDraft(
            flow.nodes,
            [...flow.edges, extraEdge, missingEdge],
            { ...base, id: 5, name: "Keep me", enabled: false },
        );

        expect(result.id).toBe(5);
        expect(result.name).toBe("Keep me");
        expect(result.enabled).toBe(false);
        expect(result.nodes[0]).toEqual({
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: {},
            position: flow.nodes[0].position,
            accountId: 12,
        });
        expect(result.nodes[1]).not.toHaveProperty("accountId");
        expect(result.edges).toEqual([
            { source: "trigger", target: "node_2", branch: "true" },
        ]);

        const withoutData: Edge = {
            id: "edge-without-data",
            source: "trigger",
            target: "node_2",
            sourceHandle: "false",
        };
        const branchFromHandle = flowToDraft(flow.nodes, [withoutData], base);
        expect(branchFromHandle.edges).toEqual([
            { source: "trigger", target: "node_2", branch: "false" },
        ]);

        const invalidBranch: Edge = {
            id: "invalid-branch",
            source: "trigger",
            target: "node_2",
            sourceHandle: "other",
        };
        expect(flowToDraft(flow.nodes, [invalidBranch], base).edges).toEqual([
            { source: "trigger", target: "node_2" },
        ]);
    });

    it("maps workflow views to drafts and inputs", () => {
        const view: WorkflowView = {
            id: 7,
            name: "Saved",
            enabled: false,
            createdAt: "2025-01-01T00:00:00Z",
            updatedAt: "2025-01-02T00:00:00Z",
            webhookUrl: "https://example.test/hook",
            nodes: [
                {
                    id: 11,
                    ...makeNode({ accountId: 9 }),
                },
                {
                    id: 12,
                    ...makeNode({
                        ref: "node_2",
                        kind: "reaction",
                        service: "github",
                        name: "create_issue",
                        params: { repo: "a/b", title: "T" },
                    }),
                },
            ],
            edges: [
                { id: 21, source: "trigger", target: "node_2", branch: "true" },
                { id: 22, source: "node_2", target: "trigger" },
            ],
        };

        const draft = viewToDraft(view);
        expect(draft).toEqual({
            id: 7,
            name: "Saved",
            enabled: false,
            nodes: [
                {
                    ref: "trigger",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                    params: {},
                    position: { x: 80, y: 80 },
                    accountId: 9,
                },
                {
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                    position: { x: 80, y: 80 },
                },
            ],
            edges: [
                { source: "trigger", target: "node_2", branch: "true" },
                { source: "node_2", target: "trigger" },
            ],
        });
        expect(draftToInput(draft)).toEqual({
            name: "Saved",
            enabled: false,
            nodes: draft.nodes,
            edges: draft.edges,
        });
    });
});

describe("validateDraft", () => {
    it("accepts a valid draft", () => {
        expect(validateDraft(validDraft(), testIndex)).toEqual([]);
    });

    it("validates top-level requirements and node refs", () => {
        expect(
            issueKeys({ ...validDraft(), name: "  ", nodes: [], edges: [] }),
        ).toEqual(
            expect.arrayContaining([
                "build.errors.nameRequired",
                "build.errors.triggerRequired",
                "build.errors.reactionRequired",
            ]),
        );

        const draft: DraftWorkflow = {
            ...validDraft(),
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "condition",
                    service: "core",
                    name: "equals",
                    params: { path: "trigger.title" },
                }),
                makeNode({
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                }),
                makeNode({
                    ref: "1bad",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                }),
                makeNode({
                    ref: "wrong_action",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                }),
            ],
            edges: [],
        };
        const issues = validateDraft(draft, testIndex);
        expect(issues.map((issue) => issue.key)).toEqual(
            expect.arrayContaining([
                "build.errors.duplicateRef",
                "build.errors.invalidRef",
                "build.errors.triggerRef",
            ]),
        );
        const issueWithValues = issues.find(
            (issue) => issue.key === "build.errors.duplicateRef",
        );
        expect(issueWithValues?.level).toBe("error");
        expect(issueWithValues?.values).toEqual({ ref: "node_2" });
    });

    it("reports unknown capabilities and parameters", () => {
        const unknown = validDraft();
        unknown.nodes[1].name = "missing";
        expect(issueKeys(unknown)).toContain("build.errors.unknownCapability");

        const unknownParam = validDraft();
        unknownParam.nodes[1].params.extra = true;
        const issues = validateDraft(unknownParam, testIndex);
        expect(issues).toContainEqual({
            level: "error",
            key: "build.errors.unknownParam",
            values: { ref: "node_2", field: "extra" },
        });
    });

    it("validates parameter values", () => {
        function draftWithParams(
            params: WorkflowNode["params"],
        ): DraftWorkflow {
            const draft = validDraft();
            draft.nodes[1].params = { repo: "a/b", title: "T", ...params };
            return draft;
        }

        const values = {
            node: capabilityNameKey(richReactionCapability),
            field: paramLabelKey(
                richReactionCapability,
                richReactionCapability.params[0],
            ),
        };
        expect(
            validateDraft(draftWithParams({ repo: " " }), testIndex),
        ).toContainEqual({
            level: "error",
            key: "build.errors.paramRequired",
            values,
        });
        expect(issueKeys(draftWithParams({ repo: 42 }))).toContain(
            "build.errors.paramType",
        );
        expect(issueKeys(draftWithParams({ body: 42 }))).toContain(
            "build.errors.paramType",
        );
        expect(issueKeys(draftWithParams({ priority: "urgent" }))).toContain(
            "build.errors.paramOption",
        );
        expect(issueKeys(draftWithParams({ priority: 2 }))).toContain(
            "build.errors.paramType",
        );
        expect(issueKeys(draftWithParams({ priority: "high" }))).not.toContain(
            "build.errors.paramOption",
        );
        expect(issueKeys(draftWithParams({ callback: 3 }))).toContain(
            "build.errors.paramType",
        );
        expect(
            issueKeys(
                draftWithParams({ callback: "https://{{ trigger.title }}" }),
            ),
        ).toContain("build.errors.paramStaticUrl");
        expect(
            issueKeys(draftWithParams({ callback: "ftp://example.test" })),
        ).toContain("build.errors.paramUrl");
        expect(issueKeys(draftWithParams({ callback: "not a url" }))).toContain(
            "build.errors.paramUrl",
        );
        expect(
            issueKeys(
                draftWithParams({ callback: "https://example.test/hook" }),
            ),
        ).not.toContain("build.errors.paramUrl");
        expect(issueKeys(draftWithParams({ retries: "3" }))).toContain(
            "build.errors.paramType",
        );
        expect(
            issueKeys(draftWithParams({ retries: Number.POSITIVE_INFINITY })),
        ).toContain("build.errors.paramType");
        expect(issueKeys(draftWithParams({ retries: 0 }))).toContain(
            "build.errors.paramMin",
        );
        expect(issueKeys(draftWithParams({ retries: 6 }))).toContain(
            "build.errors.paramMax",
        );
        expect(issueKeys(draftWithParams({ retries: 3 }))).not.toContain(
            "build.errors.paramMax",
        );
        expect(issueKeys(draftWithParams({ private: "yes" }))).toContain(
            "build.errors.paramType",
        );
        expect(issueKeys(draftWithParams({ private: true }))).not.toContain(
            "build.errors.paramType",
        );
        expect(
            issueKeys(draftWithParams({ labels: { any: ["json"] } })),
        ).toEqual([]);
    });

    function conditionDraft(path: string | number): DraftWorkflow {
        return {
            id: null,
            name: "Condition",
            enabled: true,
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "condition",
                    service: "core",
                    name: "equals",
                    params: { path },
                    position: { x: 400, y: 80 },
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                    position: { x: 700, y: 0 },
                }),
                makeNode({
                    ref: "node_4",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                    position: { x: 700, y: 160 },
                }),
            ],
            edges: [
                { source: "trigger", target: "node_2" },
                { source: "node_2", target: "node_3", branch: "true" },
                { source: "node_2", target: "node_4", branch: "false" },
            ],
        };
    }

    it("validates condition paths", () => {
        expect(
            validateDraft(conditionDraft("trigger.title"), testIndex),
        ).toEqual([]);
        expect(issueKeys(conditionDraft("bad path"))).toContain(
            "build.errors.paramPath",
        );
        expect(issueKeys(conditionDraft("trigger.missing"))).toContain(
            "build.errors.templateKey",
        );
        expect(issueKeys(conditionDraft("trigger.title.nested"))).toContain(
            "build.errors.templateNested",
        );
        expect(issueKeys(conditionDraft("node_3.publishes"))).toContain(
            "build.errors.templateRoot",
        );
        expect(issueKeys(conditionDraft(42))).toContain(
            "build.errors.paramType",
        );
        expect(issueKeys(conditionDraft(""))).toContain(
            "build.errors.paramRequired",
        );
        const missing = conditionDraft("trigger.payload");
        missing.nodes[1].params = {};
        expect(issueKeys(missing)).toContain("build.errors.paramRequired");
    });

    it("validates template references", () => {
        function draftWithTitle(title: string) {
            const draft = validDraft();
            draft.nodes[1].params.title = title;
            return draft;
        }

        expect(
            issueKeys(draftWithTitle("Hello {{ trigger.payload.name }}")),
        ).toEqual([]);
        expect(
            issueKeys(draftWithTitle("Hello {{trigger.missing}}")),
        ).toContain("build.errors.templateKey");
        expect(
            issueKeys(draftWithTitle("Hello {{trigger.title.nested}}")),
        ).toContain("build.errors.templateNested");
        expect(issueKeys(draftWithTitle("Hello {{other.key}}"))).toContain(
            "build.errors.templateRoot",
        );
        expect(issueKeys(draftWithTitle("Hello {{missing.key}}"))).toContain(
            "build.errors.templateRoot",
        );
        expect(issueKeys(draftWithTitle("Hello {{trigger.missing"))).toContain(
            "build.errors.templateSyntax",
        );
        expect(issueKeys(draftWithTitle("Hello {{}}"))).toContain(
            "build.errors.templateSyntax",
        );
        expect(issueKeys(draftWithTitle("Hello {{bad path}}"))).toContain(
            "build.errors.templateSyntax",
        );
        expect(issueKeys(draftWithTitle("{{trigger}}"))).toContain(
            "build.errors.templateKey",
        );

        const labels = draftWithTitle("ok");
        labels.nodes[1].params.labels = {
            nested: ["{{trigger.title}}", "{{trigger.nope}}"],
        };
        expect(issueKeys(labels)).toContain("build.errors.templateKey");

        const nonTriggerAction: DraftWorkflow = {
            id: null,
            name: "Actions",
            enabled: true,
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "action",
                    service: "webhook",
                    name: "received",
                    position: { x: 400, y: 80 },
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                    position: { x: 700, y: 80 },
                }),
            ],
            edges: [
                { source: "trigger", target: "node_2" },
                { source: "node_2", target: "node_3" },
            ],
        };
        nonTriggerAction.nodes[2].params = { text: "{{node_2.payload}}" };
        expect(issueKeys(nonTriggerAction)).toContain(
            "build.errors.templateRoot",
        );
    });

    it("validates edges", () => {
        const unknown = validDraft();
        unknown.edges = [{ source: "missing", target: "node_2" }];
        expect(issueKeys(unknown)).toContain("build.errors.edgeUnknown");

        const self = validDraft();
        self.edges = [{ source: "trigger", target: "trigger" }];
        expect(issueKeys(self)).toContain("build.errors.edgeSelf");

        const duplicate = validDraft();
        duplicate.edges = [
            { source: "trigger", target: "node_2" },
            { source: "trigger", target: "node_2" },
        ];
        expect(issueKeys(duplicate)).toContain("build.errors.edgeDuplicate");

        const branching = conditionDraft("trigger.title");
        branching.edges[1] = { source: "node_2", target: "node_3" };
        expect(issueKeys(branching)).toContain(
            "build.errors.edgeBranchRequired",
        );

        const branchOnTrigger = validDraft();
        branchOnTrigger.edges = [
            { source: "trigger", target: "node_2", branch: "true" },
        ];
        expect(issueKeys(branchOnTrigger)).toContain("build.errors.edgeBranch");

        const branchTarget = conditionDraft("trigger.title");
        branchTarget.edges[1] = {
            source: "node_2",
            target: "trigger",
            branch: "true",
        };
        expect(issueKeys(branchTarget)).toContain("build.errors.branchTarget");

        const missingBranch = conditionDraft("trigger.title");
        missingBranch.edges = missingBranch.edges.slice(0, 1);
        expect(issueKeys(missingBranch)).toContain(
            "build.errors.conditionBranches",
        );
        expect(issueKeys(missingBranch)).toContain("build.errors.unreachable");

        const merged = conditionDraft("trigger.title");
        merged.edges = [
            { source: "trigger", target: "node_2" },
            { source: "node_2", target: "node_3", branch: "true" },
            { source: "node_2", target: "node_3", branch: "false" },
        ];
        expect(issueKeys(merged)).toContain("build.errors.branchMerged");
        expect(issueKeys(merged)).toContain("build.errors.multipleIncoming");
    });

    it("validates node connectivity", () => {
        const actionIncoming = validDraft();
        actionIncoming.edges = [{ source: "node_2", target: "trigger" }];
        expect(issueKeys(actionIncoming)).toContain(
            "build.errors.actionIncoming",
        );

        const multipleIncoming: DraftWorkflow = {
            ...validDraft(),
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                    params: { repo: "a/b", title: "T" },
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
            ],
            edges: [
                { source: "trigger", target: "node_2" },
                { source: "node_3", target: "node_2" },
            ],
        };
        expect(issueKeys(multipleIncoming)).toContain(
            "build.errors.multipleIncoming",
        );
        expect(issueKeys(multipleIncoming)).toContain(
            "build.errors.unreachable",
        );

        const tooManyOutgoing: DraftWorkflow = {
            ...validDraft(),
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
            ],
            edges: [
                { source: "trigger", target: "node_2" },
                { source: "trigger", target: "node_3" },
            ],
        };
        expect(issueKeys(tooManyOutgoing)).toContain(
            "build.errors.tooManyOutgoing",
        );

        const duplicateReaction = conditionDraft("trigger.title");
        duplicateReaction.nodes[2] = makeNode({
            ref: "node_3",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            params: { repo: "a/b", title: "T" },
        });
        duplicateReaction.nodes[3] = makeNode({
            ref: "node_4",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            params: { repo: "a/b", title: "T" },
        });
        expect(issueKeys(duplicateReaction)).toEqual([
            "build.warnings.duplicateReaction",
        ]);
    });
});

describe("connectionError", () => {
    function connection(overrides: Partial<Connection>): Connection {
        return {
            source: "trigger",
            target: "node_2",
            sourceHandle: null,
            targetHandle: null,
            ...overrides,
        };
    }

    it("accepts valid connections", () => {
        expect(
            connectionError({ ...validDraft(), edges: [] }, connection({})),
        ).toBeNull();
    });

    it("rejects unknown, self, target and duplicate connections", () => {
        const draft = validDraft();
        expect(connectionError(draft, connection({ source: undefined }))).toBe(
            "build.errors.connectionUnknown",
        );
        expect(connectionError(draft, connection({ target: undefined }))).toBe(
            "build.errors.connectionUnknown",
        );
        expect(
            connectionError(
                draft,
                connection({ source: "node_2", target: "node_2" }),
            ),
        ).toBe("build.errors.connectionSelf");
        expect(connectionError(draft, connection({ source: "missing" }))).toBe(
            "build.errors.connectionUnknown",
        );
        expect(
            connectionError(
                draft,
                connection({ source: "node_2", target: "trigger" }),
            ),
        ).toBe("build.errors.connectionTargetTrigger");
        expect(connectionError(draft, connection({}))).toBe(
            "build.errors.connectionDuplicate",
        );
        expect(connectionError(draft, connection({ target: "missing" }))).toBe(
            "build.errors.connectionUnknown",
        );
    });

    it("enforces connection rules per node kind", () => {
        const draft: DraftWorkflow = {
            id: null,
            name: "Graph",
            enabled: true,
            nodes: [
                makeNode(),
                makeNode({
                    ref: "node_2",
                    kind: "condition",
                    service: "core",
                    name: "equals",
                    params: { path: "trigger.title" },
                }),
                makeNode({
                    ref: "node_3",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
                makeNode({
                    ref: "node_4",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
                makeNode({
                    ref: "node_5",
                    kind: "condition",
                    service: "core",
                    name: "equals",
                    params: { path: "trigger.title" },
                }),
            ],
            edges: [{ source: "trigger", target: "node_2" }],
        };

        expect(
            connectionError(
                draft,
                connection({
                    source: "node_2",
                    target: "node_3",
                    sourceHandle: null,
                }),
            ),
        ).toBe("build.errors.connectionBranch");
        expect(
            connectionError(
                draft,
                connection({
                    source: "node_2",
                    target: "node_5",
                    sourceHandle: "true",
                }),
            ),
        ).toBe("build.errors.connectionBranchTarget");
        expect(
            connectionError(
                draft,
                connection({
                    source: "node_2",
                    target: "node_3",
                    sourceHandle: "true",
                }),
            ),
        ).toBeNull();

        const branchUsed: DraftWorkflow = {
            ...draft,
            edges: [
                ...draft.edges,
                { source: "node_2", target: "node_3", branch: "true" },
            ],
        };
        expect(
            connectionError(
                branchUsed,
                connection({
                    source: "node_2",
                    target: "node_4",
                    sourceHandle: "true",
                }),
            ),
        ).toBe("build.errors.connectionBranchUsed");
        expect(
            connectionError(
                branchUsed,
                connection({
                    source: "node_2",
                    target: "node_3",
                    sourceHandle: "false",
                }),
            ),
        ).toBe("build.errors.connectionBranchMerge");

        const outgoing: DraftWorkflow = {
            ...draft,
            nodes: [
                ...draft.nodes,
                makeNode({
                    ref: "node_6",
                    kind: "reaction",
                    service: "webhook",
                    name: "request",
                    params: {},
                }),
            ],
            edges: [...draft.edges, { source: "node_3", target: "node_4" }],
        };
        expect(
            connectionError(
                outgoing,
                connection({ source: "node_3", target: "node_6" }),
            ),
        ).toBe("build.errors.connectionOutgoing");
        expect(
            connectionError(
                outgoing,
                connection({ source: "node_6", target: "node_4" }),
            ),
        ).toBe("build.errors.connectionIncoming");
    });
});
