import { render, screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { server } from "~/test/server";
import ExternalAuthProviders from "./ExternalAuthProviders";

describe("ExternalAuthProviders", () => {
    it("renders a link for each configured provider", async () => {
        server.use(
            http.get("http://localhost:8080/auth/providers", () =>
                HttpResponse.json({
                    providers: [
                        {
                            id: "github",
                            name: "GitHub",
                            description: "GitHub login",
                            type: "oauth2",
                        },
                        {
                            id: "oidc",
                            name: "Company SSO",
                            description: "OIDC login",
                            type: "oidc",
                        },
                    ],
                }),
            ),
        );
        render(<ExternalAuthProviders />);

        const github = await screen.findByRole("link", {
            name: "Continue with GitHub",
        });
        expect(github).toHaveAttribute(
            "href",
            "http://localhost:8080/auth/providers/github/login",
        );
        expect(
            screen.getByRole("link", { name: "Continue with Company SSO" }),
        ).toHaveAttribute(
            "href",
            "http://localhost:8080/auth/providers/oidc/login",
        );
    });

    it("renders nothing when no provider is configured", async () => {
        server.use(
            http.get("http://localhost:8080/auth/providers", () =>
                HttpResponse.json({ providers: [] }),
            ),
        );
        const { container } = render(<ExternalAuthProviders />);
        await waitFor(() => expect(container).toBeEmptyDOMElement());
    });
});
