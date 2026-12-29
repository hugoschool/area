import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
    type CatalogCapability,
    type CatalogParam,
    type JsonValue,
    paramLabelKey,
    paramOptionKey,
} from "~/lib/catalog";
import type { FlowNode } from "~/lib/workflow";

interface InspectorProps {
    name: string;
    enabled: boolean;
    selected: FlowNode | null;
    onNameChange: (name: string) => void;
    onEnabledChange: (enabled: boolean) => void;
    onParamChange: (key: string, value: JsonValue) => void;
    onRemove: () => void;
}

const fieldClass =
    "w-full rounded-md border border-neutral-300 bg-transparent px-2 py-1.5 dark:border-neutral-700";

function OutputsGuide() {
    const { t } = useTranslation();

    return (
        <section
            aria-labelledby="outputs-guide-heading"
            className="rounded-lg bg-neutral-50 p-3 text-xs dark:bg-neutral-900"
        >
            <h3 id="outputs-guide-heading" className="font-medium">
                {t("build.outputs.guideTitle")}
            </h3>
            <p className="mt-1 text-neutral-500">{t("build.outputs.guide")}</p>
            <p className="mt-2 flex flex-wrap items-center gap-1.5 text-neutral-500">
                {t("build.outputs.example")}
                <code className="rounded bg-white px-1.5 py-0.5 font-mono text-[10px] text-neutral-800 dark:bg-neutral-800 dark:text-neutral-100">
                    {"{{trigger.subject}}"}
                </code>
            </p>
            <p className="mt-1 text-neutral-500">
                {t("build.outputs.conditionHint")}
            </p>
        </section>
    );
}

function OutputsSection({
    refName,
    capability,
}: {
    refName: string;
    capability: CatalogCapability;
}) {
    const { t } = useTranslation();
    const [copiedKey, setCopiedKey] = useState<string | null>(null);

    async function copyReference(key: string) {
        if (!navigator.clipboard?.writeText) {
            return;
        }
        const reference = `{{${refName}.${key}}}`;
        try {
            await navigator.clipboard.writeText(reference);
            setCopiedKey(key);
            window.setTimeout(() => {
                setCopiedKey((current) => (current === key ? null : current));
            }, 1500);
        } catch {
            // Clipboard access can be denied; the reference stays selectable.
        }
    }

    return (
        <section
            aria-labelledby="inspector-outputs-heading"
            className="flex flex-col gap-2 border-t border-neutral-200 pt-3 dark:border-neutral-800"
        >
            <h3 id="inspector-outputs-heading" className="font-medium">
                {t("build.outputs.title")}
            </h3>
            {capability.publishes.length === 0 ? (
                <p className="text-neutral-500">{t("build.outputs.none")}</p>
            ) : (
                <ul className="flex flex-col gap-2">
                    {capability.publishes.map((publish) => {
                        const reference = `{{${refName}.${publish.key}}}`;
                        const copied = copiedKey === publish.key;
                        const typeLabel = t(
                            `build.outputs.types.${publish.type}`,
                            { defaultValue: publish.type },
                        );
                        return (
                            <li
                                key={publish.key}
                                className="flex items-start justify-between gap-2 rounded-lg border border-neutral-200 p-2 dark:border-neutral-800"
                            >
                                <div className="flex min-w-0 flex-col gap-0.5">
                                    <div className="flex flex-wrap items-center gap-1.5">
                                        <code className="text-xs font-semibold">
                                            {publish.key}
                                        </code>
                                        <span className="rounded bg-neutral-100 px-1.5 py-0.5 text-[10px] text-neutral-600 dark:bg-neutral-800 dark:text-neutral-300">
                                            {typeLabel}
                                        </span>
                                        {publish.label &&
                                            publish.label !== publish.key && (
                                                <span className="text-[10px] text-neutral-500">
                                                    {publish.label}
                                                </span>
                                            )}
                                    </div>
                                    {publish.description && (
                                        <p className="text-xs text-neutral-500">
                                            {publish.description}
                                        </p>
                                    )}
                                    <code className="break-all text-[10px] text-neutral-500">
                                        {reference}
                                    </code>
                                </div>
                                <button
                                    type="button"
                                    onClick={() =>
                                        void copyReference(publish.key)
                                    }
                                    aria-label={t("build.outputs.copy", {
                                        key: `${refName}.${publish.key}`,
                                    })}
                                    className="shrink-0 rounded-md border border-neutral-300 px-2 py-1 text-[10px] font-medium hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800"
                                >
                                    {copied
                                        ? t("build.outputs.copied")
                                        : t("build.outputs.copyShort")}
                                </button>
                            </li>
                        );
                    })}
                </ul>
            )}
            <OutputsGuide />
        </section>
    );
}

function JsonParamField({
    id,
    value,
    onChange,
}: {
    id: string;
    value: JsonValue | undefined;
    onChange: (value: JsonValue) => void;
}) {
    const { t } = useTranslation();
    const [text, setText] = useState(
        () => JSON.stringify(value ?? null, null, 2) ?? "",
    );
    const [invalid, setInvalid] = useState(false);

    return (
        <div className="flex flex-col gap-1">
            <textarea
                id={id}
                value={text}
                spellCheck={false}
                onChange={(event) => {
                    const next = event.target.value;
                    setText(next);
                    if (next.trim() === "") {
                        setInvalid(false);
                        onChange(null);
                        return;
                    }
                    try {
                        onChange(JSON.parse(next) as JsonValue);
                        setInvalid(false);
                    } catch {
                        setInvalid(true);
                    }
                }}
                className={`${fieldClass} min-h-20 font-mono text-xs`}
            />
            {invalid && (
                <span className="text-xs text-red-600 dark:text-red-400">
                    {t("build.inspector.jsonInvalid")}
                </span>
            )}
        </div>
    );
}

function ParamField({
    capability,
    param,
    value,
    onChange,
}: {
    capability: CatalogCapability;
    param: CatalogParam;
    value: JsonValue | undefined;
    onChange: (value: JsonValue) => void;
}) {
    const { t } = useTranslation();
    const id = `${capability.service}-${capability.name}-${param.key}`;
    const label = t(paramLabelKey(capability, param), {
        defaultValue: param.label ?? param.key,
    });
    const common = (
        <>
            {label}
            {param.required && <span className="text-red-500"> *</span>}
        </>
    );

    if (param.type === "boolean") {
        return (
            <label className="flex items-center gap-2">
                <input
                    id={id}
                    type="checkbox"
                    checked={value === true}
                    onChange={(event) => onChange(event.target.checked)}
                />
                {common}
            </label>
        );
    }

    if (param.type === "json") {
        return (
            <label htmlFor={id} className="flex flex-col gap-1">
                {common}
                <JsonParamField id={id} value={value} onChange={onChange} />
            </label>
        );
    }

    if (param.type === "select") {
        return (
            <label htmlFor={id} className="flex flex-col gap-1">
                {common}
                <select
                    id={id}
                    value={typeof value === "string" ? value : ""}
                    onChange={(event) => onChange(event.target.value)}
                    className={fieldClass}
                >
                    <option value="">
                        {t("build.inspector.selectPlaceholder")}
                    </option>
                    {(param.options ?? []).map((option) => (
                        <option key={option.value} value={option.value}>
                            {t(
                                paramOptionKey(capability, param, option.value),
                                {
                                    defaultValue: option.label,
                                },
                            )}
                        </option>
                    ))}
                </select>
                {param.description && (
                    <span className="text-xs text-neutral-500">
                        {param.description}
                    </span>
                )}
            </label>
        );
    }

    if (param.type === "number") {
        const numeric = typeof value === "number" ? value : "";
        return (
            <label htmlFor={id} className="flex flex-col gap-1">
                {common}
                <input
                    id={id}
                    type="number"
                    value={numeric}
                    min={param.min}
                    max={param.max}
                    onChange={(event) => {
                        const raw = event.target.value;
                        if (raw === "") {
                            onChange(null);
                            return;
                        }
                        const parsed = Number(raw);
                        if (Number.isFinite(parsed)) onChange(parsed);
                    }}
                    className={fieldClass}
                />
                {(param.min !== undefined || param.max !== undefined) && (
                    <span className="text-xs text-neutral-500">
                        {param.min ?? "—"} … {param.max ?? "—"}
                    </span>
                )}
            </label>
        );
    }

    if (param.type === "text") {
        return (
            <label htmlFor={id} className="flex flex-col gap-1">
                {common}
                <textarea
                    id={id}
                    value={typeof value === "string" ? value : ""}
                    onChange={(event) => onChange(event.target.value)}
                    placeholder={param.description}
                    className={`${fieldClass} min-h-20`}
                />
            </label>
        );
    }

    return (
        <label htmlFor={id} className="flex flex-col gap-1">
            {common}
            <input
                id={id}
                type={
                    param.type === "url"
                        ? "url"
                        : param.secret
                          ? "password"
                          : "text"
                }
                value={typeof value === "string" ? value : ""}
                onChange={(event) => onChange(event.target.value)}
                className={fieldClass}
            />
            {param.description && (
                <span className="text-xs text-neutral-500">
                    {param.description}
                </span>
            )}
        </label>
    );
}

export default function Inspector({
    name,
    enabled,
    selected,
    onNameChange,
    onEnabledChange,
    onParamChange,
    onRemove,
}: InspectorProps) {
    const { t } = useTranslation();

    if (!selected) {
        return (
            <div className="flex flex-col gap-3 p-3 text-sm sm:p-4">
                <h2 className="font-medium">{t("build.inspector.settings")}</h2>
                <label htmlFor="workflow-name" className="flex flex-col gap-1">
                    {t("build.inspector.name")}
                    <input
                        id="workflow-name"
                        type="text"
                        value={name}
                        onChange={(event) => onNameChange(event.target.value)}
                        className={fieldClass}
                    />
                </label>
                <label className="flex items-center gap-2">
                    <input
                        type="checkbox"
                        checked={enabled}
                        onChange={(event) =>
                            onEnabledChange(event.target.checked)
                        }
                    />
                    {t("build.inspector.enabled")}
                </label>
                <p className="text-neutral-500">
                    {t("build.inspector.noSelection")}
                </p>
                <OutputsGuide />
            </div>
        );
    }

    const capability = selected.data.capability;
    const title = t(
        `build.catalog.capabilities.${capability.service}.${capability.name}.name`,
        { defaultValue: capability.displayName },
    );
    const kindLabel = t(`build.kinds.${capability.kind}`, {
        defaultValue: capability.kind,
    });

    return (
        <div className="flex flex-col gap-3 p-3 text-sm sm:p-4">
            <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                    <h2 className="break-words font-medium">{title}</h2>
                    <p className="text-xs text-neutral-500">
                        {kindLabel} · {capability.service}/{capability.name}
                    </p>
                    <p className="text-xs text-neutral-500">
                        ref: {selected.id}
                    </p>
                </div>
                <button
                    type="button"
                    onClick={onRemove}
                    className="shrink-0 text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("build.inspector.remove")}
                </button>
            </div>
            {capability.params.length === 0 && (
                <p className="text-neutral-500">
                    {t("build.inspector.noParameters")}
                </p>
            )}
            {capability.params.map((param) => (
                <ParamField
                    key={`${selected.id}-${param.key}`}
                    capability={capability}
                    param={param}
                    value={selected.data.params[param.key]}
                    onChange={(value) => onParamChange(param.key, value)}
                />
            ))}
            <OutputsSection refName={selected.id} capability={capability} />
        </div>
    );
}
