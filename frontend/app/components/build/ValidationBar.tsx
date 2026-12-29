import { useTranslation } from "react-i18next";
import type { DraftWorkflow, ValidationIssue } from "~/lib/workflow";

interface ValidationBarProps {
    draft: DraftWorkflow;
    issues: ValidationIssue[];
    serverDetails: string[];
    connectionMessage: string | null;
}

export default function ValidationBar({
    draft,
    issues,
    serverDetails,
    connectionMessage,
}: ValidationBarProps) {
    const { t } = useTranslation();
    const triggerCount = draft.nodes.filter(
        (node) => node.kind === "action",
    ).length;
    const conditionCount = draft.nodes.filter(
        (node) => node.kind === "condition",
    ).length;
    const reactionCount = draft.nodes.filter(
        (node) => node.kind === "reaction",
    ).length;

    return (
        <div className="flex max-h-40 flex-col gap-1 overflow-y-auto border-t border-neutral-300 bg-white px-3 py-2 text-xs text-neutral-500 dark:border-neutral-700 dark:bg-neutral-950 sm:text-sm">
            <span>
                {t("build.validation.triggers", { count: triggerCount })}
                {" · "}
                {t("build.validation.conditions", { count: conditionCount })}
                {" · "}
                {t("build.validation.reactions", { count: reactionCount })}
            </span>
            {connectionMessage && (
                <span className="text-red-600 dark:text-red-400">
                    {t(connectionMessage)}
                </span>
            )}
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
            {serverDetails.map((detail) => (
                <span key={detail} className="text-red-600 dark:text-red-400">
                    {detail}
                </span>
            ))}
        </div>
    );
}
