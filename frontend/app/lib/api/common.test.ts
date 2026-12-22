import { getApiUrl, getDefaultApiUrl, resetApiUrl, setApiUrl } from "./common";

describe("API URL configuration", () => {
    beforeEach(() => {
        localStorage.clear();
    });

    it("returns the normalized default URL", () => {
        expect(getDefaultApiUrl()).toBe("http://localhost:8080");
        expect(getApiUrl()).toBe("http://localhost:8080");
    });

    it("reads and normalizes the stored URL", () => {
        localStorage.setItem("api-url", "https://api.example.test/base/");
        expect(getApiUrl()).toBe("https://api.example.test/base");

        localStorage.setItem("api-url", "api.example.test/");
        expect(getApiUrl()).toBe("http://api.example.test");

        localStorage.setItem("api-url", "   ");
        expect(getApiUrl()).toBe("http://localhost:8080");

        localStorage.setItem("api-url", "ftp://example.test");
        expect(getApiUrl()).toBe("http://localhost:8080");
    });

    it("stores normalized URLs and resets to the default", () => {
        expect(setApiUrl("  example.com/api/ ")).toBe("http://example.com/api");
        expect(localStorage.getItem("api-url")).toBe("http://example.com/api");

        expect(setApiUrl("https://secure.example.com/")).toBe(
            "https://secure.example.com",
        );
        expect(localStorage.getItem("api-url")).toBe(
            "https://secure.example.com",
        );

        resetApiUrl();
        expect(localStorage.getItem("api-url")).toBeNull();
        expect(getApiUrl()).toBe("http://localhost:8080");
    });

    it.each(["", "   ", "ftp://example.test", "javascript:alert(1)"])(
        "rejects invalid URL %j",
        (value) => {
            expect(() => setApiUrl(value)).toThrow();
        },
    );

    it("uses the default URL when window is unavailable", () => {
        localStorage.setItem("api-url", "https://ignored.example.test");
        vi.stubGlobal("window", undefined);
        try {
            expect(getApiUrl()).toBe("http://localhost:8080");
        } finally {
            vi.unstubAllGlobals();
        }
    });
});
