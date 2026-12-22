import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { MemoryRouter, useLocation } from "react-router";
import { server } from "~/test/server";
import WorkflowPicker from "./WorkflowPicker";

const base = "http://localhost:8080";

function Harness({
    currentId = null,
    dirty = false,
}: {
    currentId?: number | null;
    dirty?: boolean;
}) {
    const location = useLocation();
    return (
        <>
            <WorkflowPicker currentId={currentId} dirty={dirty} />
            <div data-testid="location">
                {location.pathname}
                {location.search}
            </div>
        </>
    );
}

function renderPicker(currentId: number | null = null, dirty = false) {
    return render(
        <MemoryRouter initialEntries={["/build"]}>
            <Harness currentId={currentId} dirty={dirty} />
        </MemoryRouter>,
    );
}

describe("WorkflowPicker", () => {
    it("lists saved workflows sorted by update time and navigates", async () => {
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({
                    workflows: [
                        {
                            id: 1,
                            name: "Older",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-01T00:00:00Z",
                        },
                        {
                            id: 2,
                            name: "  ",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-05T00:00:00Z",
                        },
                    ],
                }),
            ),
        );
        const user = userEvent.setup();
        renderPicker();

        const select = screen.getByLabelText("Saved workflows");
        await waitFor(() =>
            expect(select).toHaveTextContent("Untitled workflow"),
        );
        const options = Array.from(select.querySelectorAll("option"));
        expect(options[0]).toHaveTextContent("Open a saved workflow…");
        expect(options[1]).toHaveTextContent("Untitled workflow");
        expect(options[2]).toHaveTextContent("Older");

        await user.selectOptions(select, "1");
        expect(screen.getByTestId("location")).toHaveTextContent("/build?id=1");
    });

    it("asks for confirmation when there are unsaved changes", async () => {
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({
                    workflows: [
                        {
                            id: 5,
                            name: "Saved",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-01T00:00:00Z",
                        },
                    ],
                }),
            ),
        );
        const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(false);
        const user = userEvent.setup();
        renderPicker(null, true);
        const select = screen.getByLabelText("Saved workflows");
        await waitFor(() => expect(select).toHaveTextContent("Saved"));

        await user.selectOptions(select, "5");

        expect(confirmSpy).toHaveBeenCalledWith(
            "Discard unsaved changes and open another workflow?",
        );
        expect(screen.getByTestId("location")).toHaveTextContent("/build");
        expect(select).toHaveValue("");

        confirmSpy.mockReturnValue(true);
        await user.selectOptions(select, "5");
        expect(screen.getByTestId("location")).toHaveTextContent("/build?id=5");
    });

    it("ignores empty selections and the current workflow", async () => {
        const confirmSpy = vi.spyOn(window, "confirm");
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({
                    workflows: [
                        {
                            id: 5,
                            name: "Current",
                            enabled: true,
                            created_at: "2025-01-01T00:00:00Z",
                            updated_at: "2025-01-01T00:00:00Z",
                        },
                    ],
                }),
            ),
        );
        const user = userEvent.setup();
        renderPicker(5, true);
        const select = screen.getByLabelText("Saved workflows");
        await waitFor(() => expect(select).toHaveTextContent("Current"));

        await user.selectOptions(select, "");
        await user.selectOptions(select, "5");

        expect(confirmSpy).not.toHaveBeenCalled();
        expect(screen.getByTestId("location")).toHaveTextContent("/build");
    });

    it("shows an empty state when there are no workflows", async () => {
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({ workflows: [] }),
            ),
        );
        renderPicker();

        const select = screen.getByLabelText("Saved workflows");
        await waitFor(() =>
            expect(select).toHaveTextContent("No saved workflows yet"),
        );
        expect(select).toBeDisabled();
    });

    it("gracefully handles fetch errors", async () => {
        server.use(
            http.get(`${base}/workflows`, () =>
                HttpResponse.json({}, { status: 500 }),
            ),
        );
        renderPicker();

        const select = screen.getByLabelText("Saved workflows");
        await waitFor(() =>
            expect(select).toHaveTextContent("No saved workflows yet"),
        );
        expect(select).toBeDisabled();
    });
});
