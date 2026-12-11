import { useTranslation } from "react-i18next";
import type { FlowNode } from "~/lib/workflow";

interface InspectorProps {
    name: string;
    enabled: boolean;
    selected: FlowNode | null;
    onNameChange: (name: string) => void;
    onEnabledChange: (enabled: boolean) => void;
    onParamChange: (key: string, value: string | boolean) => void;
    onRemove: () => void;
}

const fieldClass =
    "border border-neutral-300 bg-transparent px-2 py-1 dark:border-neutral-700";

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

    return (
        <aside className="flex w-72 flex-col gap-3 overflow-y-auto border-l border-neutral-300 bg-white p-3 text-sm dark:border-neutral-700 dark:bg-neutral-950">
            {selected ? (
                <>
                    <div className="flex items-center justify-between">
                        <h2 className="font-medium">
                            {t(selected.data.catalog.nameKey)}
                        </h2>
                        <button
                            type="button"
                            onClick={onRemove}
                            className="text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                        >
                            {t("build.inspector.remove")}
                        </button>
                    </div>
                    {selected.data.catalog.fields.length === 0 && (
                        <p className="text-neutral-500">
                            {t("build.inspector.noParameters")}
                        </p>
                    )}
                    {selected.data.catalog.fields.map((field) => {
                        const value = selected.data.params[field.key];
                        const fieldId = `${selected.id}-${field.key}`;
                        return (
                            <label
                                key={field.key}
                                htmlFor={fieldId}
                                className="flex flex-col gap-1"
                            >
                                {t(field.labelKey)}
                                {field.type === "select" ? (
                                    <select
                                        id={fieldId}
                                        value={
                                            typeof value === "string"
                                                ? value
                                                : ""
                                        }
                                        onChange={(event) =>
                                            onParamChange(
                                                field.key,
                                                event.target.value,
                                            )
                                        }
                                        className={fieldClass}
                                    >
                                        <option value="">
                                            {t(
                                                "build.inspector.selectPlaceholder",
                                            )}
                                        </option>
                                        {field.options?.map((option) => (
                                            <option
                                                key={option.value}
                                                value={option.value}
                                            >
                                                {t(option.labelKey)}
                                            </option>
                                        ))}
                                    </select>
                                ) : field.type === "boolean" ? (
                                    <input
                                        id={fieldId}
                                        type="checkbox"
                                        checked={value === true}
                                        onChange={(event) =>
                                            onParamChange(
                                                field.key,
                                                event.target.checked,
                                            )
                                        }
                                    />
                                ) : (
                                    <input
                                        id={fieldId}
                                        type="text"
                                        value={
                                            typeof value === "string"
                                                ? value
                                                : ""
                                        }
                                        placeholder={field.placeholder}
                                        onChange={(event) =>
                                            onParamChange(
                                                field.key,
                                                event.target.value,
                                            )
                                        }
                                        className={fieldClass}
                                    />
                                )}
                            </label>
                        );
                    })}
                </>
            ) : (
                <>
                    <h2 className="font-medium">
                        {t("build.inspector.settings")}
                    </h2>
                    <label
                        htmlFor="workflow-name"
                        className="flex flex-col gap-1"
                    >
                        {t("build.inspector.name")}
                        <input
                            id="workflow-name"
                            type="text"
                            value={name}
                            onChange={(event) =>
                                onNameChange(event.target.value)
                            }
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
                </>
            )}
        </aside>
    );
}
