import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

export default defineConfig({
    resolve: {
        alias: {
            "~": fileURLToPath(new URL("./app", import.meta.url)),
        },
    },
    test: {
        environment: "jsdom",
        globals: true,
        setupFiles: ["./app/test/setup.ts"],
        include: ["app/**/*.{test,spec}.{ts,tsx}"],
        clearMocks: true,
        restoreMocks: true,
        unstubEnvs: true,
        unstubGlobals: true,
        coverage: {
            provider: "v8",
            reportsDirectory: "./coverage",
            reporter: ["text", "html", "lcov", "json-summary"],
            include: ["app/**/*.{ts,tsx}"],
            exclude: [
                "app/**/*.{test,spec}.{ts,tsx}",
                "app/test/**",
                "app/routes.ts",
            ],
        },
    },
});
