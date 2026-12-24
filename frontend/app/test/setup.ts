import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterAll, afterEach, beforeAll, beforeEach, vi } from "vitest";
import "./i18n";
import { server } from "./server";

beforeAll(() => {
    server.listen({ onUnhandledFrame: "error" });
});

beforeEach(() => {
    server.use(
        http.get("http://localhost:8080/auth/providers", () =>
            HttpResponse.json({ providers: [] }),
        ),
    );
});

afterEach(() => {
    cleanup();
    server.resetHandlers();
    localStorage.clear();
});

afterAll(() => {
    server.close();
});

Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
        matches: false,
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
    })),
});

class ResizeObserverStub implements ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
}

globalThis.ResizeObserver = ResizeObserverStub;

Element.prototype.scrollIntoView = vi.fn();
