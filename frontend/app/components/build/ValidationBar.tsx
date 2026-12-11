import { useTranslation } from "react-i18next";
import type { ValidationIssue } from "~/lib/workflow";

interface ValidationBarProps {
    draft: {
        trigger?: unknown;
        actions: unknown[];
    };
    issues: ValidationIssue[];
}

export default function ValidationBar({ draft, issues }: ValidationBarProps) {
    const { t } = useTranslation();
    const triggerCount = draft.trigger ? 1 : 0;
    const actionCount = draft.actions.length;

    return (
        <div className="flex flex-col gap-1 border-t border-neutral-300 bg-white px-3 py-2 text-sm text-neutral-500 dark:border-neutral-700 dark:bg-neutral-950">
            <span>
                {t("build.validation.triggers", { count: triggerCount })}
                {" · "}
                {t("build.validation.actions", { count: actionCount })}
            </span>
            {issues.map((issue) => {
                const values = issue.values
                    ? Object.fromEntries(
                          Object.entries(issue.values).map(([key, value]) => [
                              key,
                              value.startsWith("build.") ? t(value) : value,
                          ]),
                      )
                    : undefined;
                const id = `${issue.key}:${
                    issue.values ? Object.values(issue.values).join("|") : ""
                }`;
                return (
                    <span
                        key={id}
                        className={
                            issue.level === "error"
                                ? "text-red-600 dark:text-red-400"
                                : "text-amber-600 dark:text-amber-400"
                        }
                    >
                        {values ? t(issue.key, values) : t(issue.key)}
                    </span>
                );
            })}
        </div>
    );
}
