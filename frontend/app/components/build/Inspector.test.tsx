import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { FlowNode } from "~/lib/workflow";
import {
    emailTriggerCapability,
    richReactionCapability,
    simpleReactionCapability,
} from "~/test/fixtures";
import Inspector from "./Inspector";

function selectedNode(): FlowNode {
    return {
        id: "node_2",
        type: "reaction",
        position: { x: 0, y: 0 },
        data: {
            capability: richReactionCapability,
            params: {
                repo: "owner/repo",
                title: "Issue title",
                body: "Body text",
                labels: { existing: true },
                private: false,
                priority: "low",
                callback: "https://example.test/hook",
                token: "secret",
                retries: 2,
            },
        },
    };
}

describe("Inspector", () => {
    it("edits workflow settings when no node is selected", async () => {
        const onNameChange = vi.fn();
        const onEnabledChange = vi.fn();
        const user = userEvent.setup();
        render(
            <Inspector
                name="My workflow"
                enabled
                selected={null}
                onNameChange={onNameChange}
                onEnabledChange={onEnabledChange}
                onParamChange={vi.fn()}
                onRemove={vi.fn()}
            />,
        );

        expect(
            screen.getByRole("heading", { name: "Workflow settings" }),
        ).toBeInTheDocument();
        expect(
            screen.getByText("Select a node to edit its parameters."),
        ).toBeInTheDocument();

        fireEvent.change(screen.getByLabelText("Name"), {
            target: { value: "Renamed" },
        });
        expect(onNameChange).toHaveBeenCalledWith("Renamed");

        await user.click(screen.getByLabelText("Enabled"));
        expect(onEnabledChange).toHaveBeenCalledWith(false);
    });

    it("shows capability details and removes the selected node", async () => {
        const onRemove = vi.fn();
        const selected = selectedNode();
        selected.data.capability = simpleReactionCapability;
        selected.data.params = {};
        const user = userEvent.setup();
        render(
            <Inspector
                name=""
                enabled
                selected={selected}
                onNameChange={vi.fn()}
                onEnabledChange={vi.fn()}
                onParamChange={vi.fn()}
                onRemove={onRemove}
            />,
        );

        expect(
            screen.getByRole("heading", { name: "Send HTTP request" }),
        ).toBeInTheDocument();
        expect(
            screen.getByText("Reaction · webhook/request"),
        ).toBeInTheDocument();
        expect(screen.getByText("ref: node_2")).toBeInTheDocument();
        expect(screen.getByText("No parameters.")).toBeInTheDocument();

        await user.click(screen.getByRole("button", { name: "Remove" }));
        expect(onRemove).toHaveBeenCalledOnce();
    });

    it("edits every parameter type", async () => {
        const onParamChange = vi.fn();
        const selected = selectedNode();
        const user = userEvent.setup();
        render(
            <Inspector
                name=""
                enabled
                selected={selected}
                onNameChange={vi.fn()}
                onEnabledChange={vi.fn()}
                onParamChange={onParamChange}
                onRemove={vi.fn()}
            />,
        );

        expect(
            screen.getByRole("heading", { name: "Create issue" }),
        ).toBeInTheDocument();

        const repo = screen.getByLabelText(/Repository/);
        const title = screen.getByLabelText(/Title/);
        const body = screen.getByLabelText(/Body/);
        const labels = screen.getByLabelText(/Labels/);
        const privateCheckbox = screen.getByLabelText(/Private/);
        const priority = screen.getByLabelText(/Priority/);
        const callback = screen.getByLabelText(/Callback/);
        const token = screen.getByLabelText(/Token/);
        const retries = screen.getByLabelText(/Retries/);

        expect(callback).toHaveAttribute("type", "url");
        expect(token).toHaveAttribute("type", "password");
        expect(retries).toHaveAttribute("type", "number");
        expect(retries).toHaveAttribute("min", "1");
        expect(retries).toHaveAttribute("max", "5");
        expect(screen.getByText("1 … 5")).toBeInTheDocument();

        fireEvent.change(repo, { target: { value: "new/repo" } });
        expect(onParamChange).toHaveBeenLastCalledWith("repo", "new/repo");

        fireEvent.change(title, { target: { value: "New title" } });
        expect(onParamChange).toHaveBeenLastCalledWith("title", "New title");

        fireEvent.change(body, { target: { value: "New body" } });
        expect(onParamChange).toHaveBeenLastCalledWith("body", "New body");

        fireEvent.change(labels, { target: { value: "{broken" } });
        expect(screen.getByText("Invalid JSON.")).toBeInTheDocument();
        const callsAfterInvalid = onParamChange.mock.calls.length;

        fireEvent.change(labels, { target: { value: '{"ok": true}' } });
        expect(onParamChange).toHaveBeenLastCalledWith("labels", {
            ok: true,
        });
        expect(screen.queryByText("Invalid JSON.")).not.toBeInTheDocument();
        expect(onParamChange.mock.calls.length).toBeGreaterThan(
            callsAfterInvalid,
        );

        fireEvent.change(labels, { target: { value: "   " } });
        expect(onParamChange).toHaveBeenLastCalledWith("labels", null);

        await user.click(privateCheckbox);
        expect(onParamChange).toHaveBeenLastCalledWith("private", true);

        fireEvent.change(priority, { target: { value: "high" } });
        expect(onParamChange).toHaveBeenLastCalledWith("priority", "high");

        fireEvent.change(callback, {
            target: { value: "https://new.example.test" },
        });
        expect(onParamChange).toHaveBeenLastCalledWith(
            "callback",
            "https://new.example.test",
        );

        fireEvent.change(token, { target: { value: "new-secret" } });
        expect(onParamChange).toHaveBeenLastCalledWith("token", "new-secret");

        fireEvent.change(retries, { target: { value: "4" } });
        expect(onParamChange).toHaveBeenLastCalledWith("retries", 4);

        fireEvent.change(retries, { target: { value: "" } });
        expect(onParamChange).toHaveBeenLastCalledWith("retries", null);
    });

    it("lists node outputs and explains how to reference them", async () => {
        const user = userEvent.setup();
        const writeText = vi.fn().mockResolvedValue(undefined);
        Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: { writeText },
        });
        const selected = selectedNode();
        selected.id = "trigger";
        selected.data.capability = emailTriggerCapability;
        selected.data.params = {};
        render(
            <Inspector
                name=""
                enabled
                selected={selected}
                onNameChange={vi.fn()}
                onEnabledChange={vi.fn()}
                onParamChange={vi.fn()}
                onRemove={vi.fn()}
            />,
        );

        expect(
            screen.getByRole("heading", { name: "Outputs" }),
        ).toBeInTheDocument();
        expect(screen.getByText("subject")).toBeInTheDocument();
        expect(screen.getByText("Decoded subject.")).toBeInTheDocument();
        expect(
            screen.getByRole("heading", { name: "How to use outputs" }),
        ).toBeInTheDocument();
        expect(screen.getAllByText("{{trigger.subject}}")).toHaveLength(2);

        await user.click(
            screen.getByRole("button", {
                name: "Copy reference for trigger.subject",
            }),
        );
        expect(writeText).toHaveBeenCalledWith("{{trigger.subject}}");
        expect(
            screen.getByRole("button", {
                name: "Copy reference for trigger.subject",
            }),
        ).toHaveTextContent("Copied");
    });

    it("renders select options and empty number bounds", () => {
        const selected = selectedNode();
        selected.data.capability = {
            ...richReactionCapability,
            params: richReactionCapability.params.map((param) =>
                param.key === "retries" || param.key === "priority"
                    ? param
                    : { ...param, required: false },
            ),
        };
        selected.data.params = { retries: "not-a-number", priority: "" };
        render(
            <Inspector
                name=""
                enabled
                selected={selected}
                onNameChange={vi.fn()}
                onEnabledChange={vi.fn()}
                onParamChange={vi.fn()}
                onRemove={vi.fn()}
            />,
        );

        const priority = screen.getByLabelText(/Priority/) as HTMLSelectElement;
        expect(
            Array.from(priority.options).map((option) => option.value),
        ).toEqual(["", "low", "high"]);
        expect(screen.getByText("Low")).toBeInTheDocument();
        expect(screen.getByText("High")).toBeInTheDocument();
        expect(screen.getByLabelText(/Retries/)).toHaveValue(null);
    });
});
