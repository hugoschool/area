import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import RunsPanel from "./RunsPanel";

const base = "http://localhost:8080";

const run = {
    id: 12,
    workflow_id: 9,
    trigger_source: "manual",
    event_key: "",
    payload: { value: 1 },
    status: "succeeded",
    error: "",
    started_at: "2025-01-03T00:00:00Z",
    finished_at: "2025-01-03T00:00:05Z",
    created_at: "2025-01-03T00:00:00Z",
};

const failedRun = {
    ...run,
    status: "failed",
    error: "Run failed",
};

describe("RunsPanel", () => {
    it("shows a prompt to save unsaved workflows", () => {
        const onUnauthorized = vi.fn();
        render(
            <RunsPanel
                workflowId={null}
                webhookUrl={null}
                enabled
                hasWebhookTrigger
                onUnauthorized={onUnauthorized}
            />,
        );

        expect(
            screen.getByText("Save the workflow to run it."),
        ).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Refresh" })).toBeDisabled();
        expect(
            screen.getByText("Save the workflow to generate a webhook URL."),
        ).toBeInTheDocument();
    });

    it("runs a workflow with a JSON object payload", async () => {
        let postBody: unknown;
        let runs: unknown[] = [];
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs }),
            ),
            http.post(`${base}/workflows/9/runs`, async ({ request }) => {
                postBody = await request.json();
                runs = [run];
                return HttpResponse.json({ run }, { status: 201 });
            }),
        );
        const user = userEvent.setup();
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={vi.fn()}
            />,
        );

        expect(await screen.findByText("No runs yet.")).toBeInTheDocument();
        const payload = screen.getByLabelText(/Manual run payload/);

        fireEvent.change(payload, { target: { value: "[]" } });
        await user.click(screen.getByRole("button", { name: "Run now" }));
        expect(
            screen.getByText("The payload must be a JSON object."),
        ).toBeInTheDocument();
        expect(postBody).toBeUndefined();

        fireEvent.change(payload, { target: { value: '{"value": 2}' } });
        await user.click(screen.getByRole("button", { name: "Run now" }));

        expect(
            await screen.findByRole("button", { name: /#12/ }),
        ).toBeInTheDocument();
        expect(postBody).toEqual({ value: 2 });
        expect(screen.getByText("Succeeded")).toBeInTheDocument();
    });

    it("loads and displays run details", async () => {
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs: [failedRun] }),
            ),
            http.get(`${base}/workflows/9/runs/12`, () =>
                HttpResponse.json({
                    run: failedRun,
                    steps: [
                        {
                            id: 1,
                            run_id: 12,
                            node_ref: "node_2",
                            kind: "reaction",
                            service: "github",
                            name: "create_issue",
                            status: "failed",
                            output: { error: "nope" },
                            error: "Step failed",
                            started_at: "2025-01-03T00:00:01Z",
                        },
                    ],
                }),
            ),
        );
        const user = userEvent.setup();
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={vi.fn()}
            />,
        );

        await user.click(await screen.findByRole("button", { name: /#12/ }));

        expect(await screen.findByText("Step failed")).toBeInTheDocument();
        expect(
            screen.getByText("node_2 · github/create_issue"),
        ).toBeInTheDocument();
        expect(screen.getByText(/nope/)).toBeInTheDocument();
        expect(screen.getByText("Run failed")).toBeInTheDocument();
    });

    it("disables running a workflow when disabled", async () => {
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
        );
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled={false}
                hasWebhookTrigger={false}
                onUnauthorized={vi.fn()}
            />,
        );

        expect(
            await screen.findByText("Enable the workflow to run it."),
        ).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Run now" })).toBeDisabled();
    });

    it("copies the webhook URL", async () => {
        const writeText = vi.fn().mockResolvedValue(undefined);
        Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: { writeText },
        });
        render(
            <RunsPanel
                workflowId={null}
                webhookUrl="https://hooks.example.test/9"
                enabled
                hasWebhookTrigger
                onUnauthorized={vi.fn()}
            />,
        );

        expect(
            screen.getByDisplayValue("https://hooks.example.test/9"),
        ).toHaveAttribute("readonly");
        fireEvent.click(screen.getByRole("button", { name: "Copy" }));

        expect(writeText).toHaveBeenCalledWith("https://hooks.example.test/9");
        expect(
            await screen.findByRole("button", { name: "Copied" }),
        ).toBeInTheDocument();
    });

    it("ignores clipboard failures", async () => {
        const writeText = vi.fn().mockRejectedValue(new Error("denied"));
        Object.defineProperty(navigator, "clipboard", {
            configurable: true,
            value: { writeText },
        });
        render(
            <RunsPanel
                workflowId={null}
                webhookUrl="https://hooks.example.test/9"
                enabled
                hasWebhookTrigger
                onUnauthorized={vi.fn()}
            />,
        );

        fireEvent.click(screen.getByRole("button", { name: "Copy" }));

        await waitFor(() => {
            expect(writeText).toHaveBeenCalled();
        });
        expect(
            screen.getByRole("button", { name: "Copy" }),
        ).toBeInTheDocument();
    });

    it("shows API and payload errors", async () => {
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json(
                    { error: "Server exploded" },
                    { status: 500 },
                ),
            ),
        );
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={vi.fn()}
            />,
        );

        expect(await screen.findByText("Server exploded")).toBeInTheDocument();
    });

    it("calls onUnauthorized on 401 responses", async () => {
        const onUnauthorized = vi.fn();
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={onUnauthorized}
            />,
        );

        await waitFor(() => expect(onUnauthorized).toHaveBeenCalledOnce());
    });

    it("handles 401 when starting a run", async () => {
        const onUnauthorized = vi.fn();
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs: [] }),
            ),
            http.post(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={onUnauthorized}
            />,
        );
        const runButton = await screen.findByRole("button", {
            name: "Run now",
        });

        await user.click(runButton);

        await waitFor(() => expect(onUnauthorized).toHaveBeenCalledOnce());
    });

    it("handles detail load failures", async () => {
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs: [run] }),
            ),
            http.get(`${base}/workflows/9/runs/12`, () =>
                HttpResponse.json({ error: "Detail missing" }, { status: 404 }),
            ),
        );
        const user = userEvent.setup();
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={vi.fn()}
            />,
        );

        await user.click(await screen.findByRole("button", { name: /#12/ }));

        expect(await screen.findByText("Detail missing")).toBeInTheDocument();
    });

    it("handles 401 when loading run details", async () => {
        const onUnauthorized = vi.fn();
        server.use(
            http.get(`${base}/workflows/9/runs`, () =>
                HttpResponse.json({ runs: [run] }),
            ),
            http.get(`${base}/workflows/9/runs/12`, () =>
                HttpResponse.json({}, { status: 401 }),
            ),
        );
        const user = userEvent.setup();
        render(
            <RunsPanel
                workflowId={9}
                webhookUrl={null}
                enabled
                hasWebhookTrigger={false}
                onUnauthorized={onUnauthorized}
            />,
        );

        await user.click(await screen.findByRole("button", { name: /#12/ }));

        await waitFor(() => expect(onUnauthorized).toHaveBeenCalledOnce());
    });
});
