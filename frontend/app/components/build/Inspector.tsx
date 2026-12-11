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
    "w-full border border-neutral-300 bg-transparent px-2 py-1 dark:border-neutral-700";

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
            <div className="flex flex-col gap-3 p-3 text-sm">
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
        <div className="flex flex-col gap-3 p-3 text-sm">
            <div className="flex items-start justify-between gap-2">
                <div>
                    <h2 className="font-medium">{title}</h2>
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
                    className="text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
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
        </div>
    );
}
