import { render, screen } from "@testing-library/react";
import type { NodeProps } from "@xyflow/react";
import type { FlowNode } from "~/lib/workflow";
import {
    actionCapability,
    conditionCapability,
    richReactionCapability,
} from "~/test/fixtures";
import ConditionNode from "./ConditionNode";
import ReactionNode from "./ReactionNode";
import TriggerNode from "./TriggerNode";

vi.mock("@xyflow/react", async () => {
    const React = await import("react");
    return {
        Handle: (props: { id?: string; type: string; className?: string }) =>
            React.createElement("span", {
                "data-testid": "handle",
                "data-handle-id": props.id ?? "",
                "data-handle-type": props.type,
            }),
        Position: { Left: "left", Right: "right" },
    };
});

function nodeProps(
    capability: FlowNode["data"]["capability"],
    selected = false,
): NodeProps<FlowNode> {
    return {
        id: "node_2",
        type: "trigger",
        data: { capability, params: {} },
        selected,
    } as unknown as NodeProps<FlowNode>;
}

describe("workflow node components", () => {
    it("renders a trigger node", () => {
        render(<TriggerNode {...nodeProps(actionCapability)} />);

        expect(screen.getByText("Webhook")).toBeInTheDocument();
        expect(screen.getByText("Incoming webhook")).toBeInTheDocument();
        expect(screen.getByText("Outputs: payload, title")).toBeInTheDocument();
        const handles = screen.getAllByTestId("handle");
        expect(handles).toHaveLength(1);
        expect(handles[0]).toHaveAttribute("data-handle-type", "source");
    });

    it("renders selected and unselected trigger styles", () => {
        const { rerender, container } = render(
            <TriggerNode {...nodeProps(actionCapability)} />,
        );
        expect(container.firstChild).toHaveClass("border-emerald-300");
        rerender(<TriggerNode {...nodeProps(actionCapability, true)} />);
        expect(container.firstChild).toHaveClass("border-emerald-500");
    });

    it("renders a condition node with both branch handles", () => {
        const { container } = render(
            <ConditionNode {...nodeProps(conditionCapability)} />,
        );

        expect(screen.getByText("Core")).toBeInTheDocument();
        expect(screen.getByText("Equals")).toBeInTheDocument();
        const handles = screen.getAllByTestId("handle");
        expect(handles).toHaveLength(3);
        expect(
            handles.map((handle) => handle.getAttribute("data-handle-id")),
        ).toEqual(["", "true", "false"]);
        expect(container.firstChild).toHaveClass("border-amber-300");
    });

    it("renders a reaction node and uses fallback labels", () => {
        const { rerender, container } = render(
            <ReactionNode
                {...nodeProps({
                    ...richReactionCapability,
                    displayName: "Custom label",
                })}
            />,
        );

        expect(screen.getByText("GitHub")).toBeInTheDocument();
        expect(screen.getByText("Custom label")).toBeInTheDocument();
        expect(screen.getAllByTestId("handle")).toHaveLength(2);
        expect(container.firstChild).toHaveClass("border-sky-300");

        rerender(
            <ReactionNode
                {...nodeProps(
                    { ...richReactionCapability, displayName: "Custom label" },
                    true,
                )}
            />,
        );
        expect(container.firstChild).toHaveClass("border-sky-500");
    });
});
