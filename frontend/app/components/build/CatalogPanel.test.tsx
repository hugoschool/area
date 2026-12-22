import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { CATALOG_DRAG_MIME } from "~/lib/catalog";
import { testIndex } from "~/test/fixtures";
import CatalogPanel from "./CatalogPanel";

describe("CatalogPanel", () => {
    it("renders capabilities grouped by kind and adds on click", async () => {
        const onAdd = vi.fn();
        const user = userEvent.setup();
        render(
            <CatalogPanel
                index={testIndex}
                canAddTrigger
                canAddCondition
                onAdd={onAdd}
                onClose={vi.fn()}
            />,
        );

        expect(
            screen.getByRole("heading", { name: "Catalog" }),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("heading", { name: "Triggers" }),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("heading", { name: "Reactions" }),
        ).toBeInTheDocument();
        expect(
            screen.getByRole("heading", { name: "Conditions" }),
        ).toBeInTheDocument();

        await user.click(
            screen.getByRole("button", { name: "Incoming webhook" }),
        );
        expect(onAdd).toHaveBeenCalledWith("action", "webhook", "received");

        await user.click(
            screen.getByRole("button", { name: "Send HTTP request" }),
        );
        expect(onAdd).toHaveBeenCalledWith("reaction", "webhook", "request");

        await user.click(screen.getByRole("button", { name: "Create issue" }));
        expect(onAdd).toHaveBeenCalledWith(
            "reaction",
            "github",
            "create_issue",
        );

        await user.click(screen.getByRole("button", { name: "Equals" }));
        expect(onAdd).toHaveBeenCalledWith("condition", "core", "equals");
    });

    it("disables capabilities that cannot be added", async () => {
        const onAdd = vi.fn();
        const user = userEvent.setup();
        render(
            <CatalogPanel
                index={testIndex}
                canAddTrigger={false}
                canAddCondition={false}
                onAdd={onAdd}
                onClose={vi.fn()}
            />,
        );

        const trigger = screen.getByRole("button", {
            name: "Incoming webhook",
        });
        const condition = screen.getByRole("button", { name: "Equals" });
        const reaction = screen.getByRole("button", {
            name: "Create issue",
        });
        expect(trigger).toBeDisabled();
        expect(trigger).toHaveAttribute("draggable", "false");
        expect(condition).toBeDisabled();
        expect(reaction).toBeEnabled();

        await user.click(trigger);
        await user.click(condition);
        expect(onAdd).not.toHaveBeenCalled();
    });

    it("starts a drag with the catalog payload", () => {
        const setData = vi.fn();
        const dataTransfer = { setData, effectAllowed: "" };
        render(
            <CatalogPanel
                index={testIndex}
                canAddTrigger
                canAddCondition
                onAdd={vi.fn()}
                onClose={vi.fn()}
            />,
        );

        const reaction = screen.getByRole("button", {
            name: "Send HTTP request",
        });
        fireEvent.dragStart(reaction, { dataTransfer });

        const payload = JSON.stringify({
            kind: "reaction",
            service: "webhook",
            name: "request",
        });
        expect(setData).toHaveBeenCalledWith(CATALOG_DRAG_MIME, payload);
        expect(setData).toHaveBeenCalledWith("text/plain", payload);
        expect(dataTransfer.effectAllowed).toBe("copy");
    });

    it("closes the panel", async () => {
        const onClose = vi.fn();
        const user = userEvent.setup();
        render(
            <CatalogPanel
                index={testIndex}
                canAddTrigger
                canAddCondition
                onAdd={vi.fn()}
                onClose={onClose}
            />,
        );

        await user.click(screen.getByRole("button", { name: "Close" }));
        expect(onClose).toHaveBeenCalledOnce();
    });
});
