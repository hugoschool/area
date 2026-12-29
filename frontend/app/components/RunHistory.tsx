import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { RunDetail, WorkflowRun } from "~/lib/workflow";

export function statusClass(status: WorkflowRun["status"]): string {
    switch (status) {
        case "succeeded":
            return "text-emerald-600 dark:text-emerald-400";
        case "failed":
            return "text-red-600 dark:text-red-400";
        case "running":
            return "text-sky-600 dark:text-sky-400";
        default:
            return "text-amber-600 dark:text-amber-400";
    }
}

export function RunDetails({ detail }: { detail: RunDetail }) {
    const { t } = useTranslation();

    return (
        <div className="flex flex-col gap-2 border-t border-neutral-200 pt-3 dark:border-neutral-800">
            <div className="flex items-center justify-between">
                <span className="text-sm font-medium">
                    {t("build.runs.steps")} · #{detail.run.id}
                </span>
                <span className={statusClass(detail.run.status)}>
                    {t(`build.runs.status.${detail.run.status}`)}
                </span>
            </div>
            {detail.run.error && (
                <p className="text-sm text-red-600 dark:text-red-400">
                    {detail.run.error}
                </p>
            )}
            {detail.steps.length === 0 ? (
                <p className="text-sm text-neutral-500">
                    {t("build.runs.noSteps")}
                </p>
            ) : (
                detail.steps.map((step) => (
                    <div
                        key={step.id}
                        className="flex flex-col gap-1 rounded-xl border border-neutral-200 p-3 text-sm dark:border-neutral-800"
                    >
                        <div className="flex items-center justify-between">
                            <span className="font-medium">
                                {step.nodeRef} · {step.service}/{step.name}
                            </span>
                            <span
                                className={
                                    step.status === "failed"
                                        ? "text-red-600 dark:text-red-400"
                                        : "text-emerald-600 dark:text-emerald-400"
                                }
                            >
                                {t(`build.runs.stepStatus.${step.status}`)}
                            </span>
                        </div>
                        {step.error && (
                            <p className="text-red-600 dark:text-red-400">
                                {step.error}
                            </p>
                        )}
                        <pre className="overflow-x-auto bg-neutral-100 p-2 text-xs dark:bg-neutral-900">
                            {JSON.stringify(step.output, null, 2)}
                        </pre>
                    </div>
                ))
            )}
        </div>
    );
}

interface RunHistoryProps {
    runs: WorkflowRun[] | null;
    detail?: RunDetail | null;
    selectedRunId?: number | null;
    error?: string;
    title?: string;
    onRefresh?: () => void;
    onSelectRun?: (run: WorkflowRun) => void;
    runHref?: (run: WorkflowRun) => string;
}

export default function RunHistory({
    runs,
    detail = null,
    selectedRunId = null,
    error = "",
    title,
    onRefresh,
    onSelectRun,
    runHref,
}: RunHistoryProps) {
    const { t, i18n } = useTranslation();
    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });
    const rowClass =
        "flex w-full flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2 text-left text-sm";
    const selectedClass = (runId: number) =>
        `${rowClass} ${selectedRunId === runId ? "font-medium" : ""}`;

    return (
        <section className="flex flex-col gap-3 border-t border-neutral-200 pt-6 dark:border-neutral-800">
            <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold">
                    {title ?? t("workflows.detail.logs")}
                </h3>
                {onRefresh && (
                    <button
                        type="button"
                        onClick={onRefresh}
                        className="text-sm text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                    >
                        {t("workflows.detail.refresh")}
                    </button>
                )}
            </div>
            {error ? (
                <p role="alert" className="text-sm text-red-600">
                    {t(error)}
                </p>
            ) : runs === null ? (
                <p className="text-sm text-neutral-500">
                    {t("workflows.detail.logsLoading")}
                </p>
            ) : runs.length === 0 ? (
                <p className="text-sm text-neutral-500">
                    {t("workflows.detail.logsEmpty")}
                </p>
            ) : (
                <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                    {runs.map((run) => {
                        const content = (
                            <>
                                <span>#{run.id}</span>
                                <span className="truncate text-neutral-500">
                                    {run.triggerSource}
                                </span>
                                <span className={statusClass(run.status)}>
                                    {t(`build.runs.status.${run.status}`)}
                                </span>
                                <span className="shrink-0 text-neutral-500">
                                    {dateFormat.format(new Date(run.createdAt))}
                                </span>
                            </>
                        );
                        return (
                            <li key={run.id}>
                                {runHref ? (
                                    <Link
                                        to={runHref(run)}
                                        className={selectedClass(run.id)}
                                    >
                                        {content}
                                    </Link>
                                ) : (
                                    <button
                                        type="button"
                                        onClick={() => onSelectRun?.(run)}
                                        className={selectedClass(run.id)}
                                    >
                                        {content}
                                    </button>
                                )}
                            </li>
                        );
                    })}
                </ul>
            )}

            {detail && <RunDetails detail={detail} />}
        </section>
    );
}
