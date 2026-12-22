import { render, screen } from "@testing-library/react";
import type { DraftWorkflow, ValidationIssue } from "~/lib/workflow";
import ValidationBar from "./ValidationBar";

const draft: DraftWorkflow = {
    id: null,
    name: "Test",
    enabled: true,
    nodes: [
        {
            ref: "trigger",
            kind: "action",
            service: "webhook",
            name: "received",
            params: {},
            position: { x: 0, y: 0 },
        },
        {
            ref: "node_2",
            kind: "condition",
            service: "core",
            name: "equals",
            params: {},
            position: { x: 0, y: 0 },
        },
        {
            ref: "node_3",
            kind: "reaction",
            service: "github",
            name: "create_issue",
            params: {},
            position: { x: 0, y: 0 },
        },
        {
            ref: "node_4",
            kind: "reaction",
            service: "webhook",
            name: "request",
            params: {},
            position: { x: 0, y: 0 },
        },
    ],
    edges: [],
};

const issues: ValidationIssue[] = [
    {
        level: "error",
        key: "build.errors.paramRequired",
        values: {
            node: "build.catalog.capabilities.webhook.received.name",
            field: "build.catalog.capabilities.webhook.request.params.url.label",
        },
    },
    {
        level: "warn",
        key: "build.warnings.duplicateReaction",
    },
];

describe("ValidationBar", () => {
    it("renders counts, messages and server details", () => {
        render(
            <ValidationBar
                draft={draft}
                issues={issues}
                serverDetails={["Server detail one"]}
                connectionMessage="build.errors.connectionSelf"
            />,
        );

        expect(screen.getByText(/1 trigger/)).toBeInTheDocument();
        expect(screen.getByText(/1 condition/)).toBeInTheDocument();
        expect(screen.getByText(/2 reactions/)).toBeInTheDocument();
        expect(
            screen.getByText("A node cannot link to itself."),
        ).toBeInTheDocument();
        expect(
            screen.getByText("Incoming webhook: URL is required."),
        ).toBeInTheDocument();
        expect(
            screen.getByText("Two reactions are identical."),
        ).toBeInTheDocument();
        expect(screen.getByText("Server detail one")).toBeInTheDocument();

        expect(
            screen
                .getByText("Incoming webhook: URL is required.")
                .closest("span"),
        ).toHaveClass("text-red-600");
        expect(
            screen.getByText("Two reactions are identical.").closest("span"),
        ).toHaveClass("text-amber-600");
    });

    it("omits optional messages", () => {
        render(
            <ValidationBar
                draft={{ ...draft, nodes: [] }}
                issues={[]}
                serverDetails={[]}
                connectionMessage={null}
            />,
        );

        expect(screen.getByText(/0 triggers/)).toBeInTheDocument();
        expect(screen.getByText(/0 conditions/)).toBeInTheDocument();
        expect(screen.getByText(/0 reactions/)).toBeInTheDocument();
    });
});
