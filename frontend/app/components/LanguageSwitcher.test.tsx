import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import i18n from "~/test/i18n";
import LanguageSwitcher from "./LanguageSwitcher";

describe("LanguageSwitcher", () => {
    afterEach(async () => {
        await i18n.changeLanguage("en");
        document.documentElement.lang = "";
    });

    it("changes the language and updates the document language", async () => {
        const user = userEvent.setup();
        render(<LanguageSwitcher />);

        expect(
            screen.getByRole("heading", { name: "Language" }),
        ).toBeInTheDocument();
        expect(document.documentElement.lang).toBe("en");
        const select = screen.getByLabelText("Language");

        await user.selectOptions(select, "fr");

        await waitFor(() => {
            expect(document.documentElement.lang).toBe("fr");
        });
        expect(select).toHaveValue("fr");
        expect(
            screen.getByRole("heading", { name: "Langue" }),
        ).toBeInTheDocument();
    });

    it("ignores selecting the current language", async () => {
        const changeLanguage = vi.spyOn(i18n, "changeLanguage");
        const user = userEvent.setup();
        render(<LanguageSwitcher />);

        await user.selectOptions(screen.getByLabelText("Language"), "en");

        expect(changeLanguage).not.toHaveBeenCalled();
    });

    it("shows an error when language change fails", async () => {
        vi.spyOn(i18n, "changeLanguage").mockRejectedValueOnce(
            new Error("failed"),
        );
        const user = userEvent.setup();
        render(<LanguageSwitcher />);

        await user.selectOptions(screen.getByLabelText("Language"), "fr");

        expect(await screen.findByRole("alert")).toHaveTextContent(
            "Could not change the language, try again.",
        );
        expect(screen.getByLabelText("Language")).toBeEnabled();
    });
});
