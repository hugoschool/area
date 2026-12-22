import {
    actionCapability,
    conditionCapability,
    richReactionCapability,
    simpleReactionCapability,
    testCatalog,
    testIndex,
    timerCapability,
} from "~/test/fixtures";
import {
    buildCatalogIndex,
    capabilityDescriptionKey,
    capabilityKey,
    capabilityNameKey,
    findCapability,
    paramLabelKey,
    paramOptionKey,
    parseCatalogDragPayload,
    serviceNameKey,
} from "./catalog";

describe("catalog helpers", () => {
    it("builds an index with grouped capabilities", () => {
        const index = buildCatalogIndex(testCatalog);

        expect(index.catalog).toBe(testCatalog);
        expect(index.services).toBe(testCatalog.services);
        expect(index.triggers).toEqual([actionCapability, timerCapability]);
        expect(index.reactions).toEqual([
            simpleReactionCapability,
            richReactionCapability,
        ]);
        expect(index.conditions).toEqual([conditionCapability]);
        expect(index.byKey.size).toBe(5);
        expect(
            index.byKey.get(
                capabilityKey("reaction", "github", "create_issue"),
            ),
        ).toBe(richReactionCapability);
    });

    it("finds capabilities by kind, service and name", () => {
        expect(findCapability(testIndex, "action", "webhook", "received")).toBe(
            actionCapability,
        );
        expect(
            findCapability(testIndex, "reaction", "github", "create_issue"),
        ).toBe(richReactionCapability);
        expect(findCapability(testIndex, "condition", "core", "equals")).toBe(
            conditionCapability,
        );
        expect(
            findCapability(testIndex, "reaction", "webhook", "received"),
        ).toBeUndefined();
        expect(
            findCapability(null, "action", "webhook", "received"),
        ).toBeUndefined();
    });

    it("builds translation keys", () => {
        expect(capabilityKey("action", "webhook", "received")).toBe(
            "action:webhook:received",
        );
        expect(serviceNameKey("github")).toBe("build.catalog.services.github");
        expect(capabilityNameKey(richReactionCapability)).toBe(
            "build.catalog.capabilities.github.create_issue.name",
        );
        expect(capabilityDescriptionKey(richReactionCapability)).toBe(
            "build.catalog.capabilities.github.create_issue.description",
        );
        const repoParam = richReactionCapability.params[0];
        expect(paramLabelKey(richReactionCapability, repoParam)).toBe(
            "build.catalog.capabilities.github.create_issue.params.repo.label",
        );
        const priorityParam = richReactionCapability.params[5];
        expect(
            paramOptionKey(richReactionCapability, priorityParam, "high"),
        ).toBe(
            "build.catalog.capabilities.github.create_issue.params.priority.options.high",
        );
    });
});

describe("parseCatalogDragPayload", () => {
    it("parses valid drag payloads", () => {
        expect(
            parseCatalogDragPayload(
                JSON.stringify({
                    kind: "reaction",
                    service: "github",
                    name: "create_issue",
                }),
            ),
        ).toEqual({
            kind: "reaction",
            service: "github",
            name: "create_issue",
        });

        expect(
            parseCatalogDragPayload(
                JSON.stringify({
                    kind: "condition",
                    service: "core",
                    name: "equals",
                }),
            ),
        ).toEqual({ kind: "condition", service: "core", name: "equals" });
    });

    it.each([
        ["invalid JSON", "not json"],
        ["empty string", ""],
        [
            "unknown kind",
            JSON.stringify({ kind: "other", service: "a", name: "b" }),
        ],
        ["missing service", JSON.stringify({ kind: "action", name: "b" })],
        ["missing name", JSON.stringify({ kind: "action", service: "a" })],
        [
            "empty service",
            JSON.stringify({ kind: "action", service: "", name: "b" }),
        ],
        [
            "empty name",
            JSON.stringify({ kind: "action", service: "a", name: "" }),
        ],
        ["null", "null"],
    ])("returns null for %s", (_label, raw) => {
        expect(parseCatalogDragPayload(raw)).toBeNull();
    });
});
