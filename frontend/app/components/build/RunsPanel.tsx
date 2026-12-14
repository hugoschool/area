import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "~/lib/api/request";
import { getRun, listRuns, runWorkflow } from "~/lib/api/workflows";
import type { JsonValue, RunDetail, WorkflowRun } from "~/lib/workflow";

interface RunsPanelProps {
    workflowId: number | null;
    webhookUrl: string | null;
    enabled: boolean;
    hasWebhookTrigger: boolean;
    onUnauthorized: () => void;
}

function statusClass(status: WorkflowRun["status"]): string {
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

export default function RunsPanel({
    workflowId,
    webhookUrl,
    enabled,
    hasWebhookTrigger,
    onUnauthorized,
}: RunsPanelProps) {
    const { t, i18n } = useTranslation();
    const [runs, setRuns] = useState<WorkflowRun[]>([]);
    const [detail, setDetail] = useState<RunDetail | null>(null);
    const [selectedRunId, setSelectedRunId] = useState<number | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [payloadText, setPayloadText] = useState("{}");
    const [payloadError, setPayloadError] = useState<string | null>(null);
    const [running, setRunning] = useState(false);
    const [copied, setCopied] = useState(false);

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "short",
        timeStyle: "short",
    });

    const describeError = useCallback(
        (err: unknown) => (err instanceof Error ? err.message : String(err)),
        [],
    );

    const handleError = useCallback(
        (err: unknown) => {
            if (err instanceof ApiError && err.status === 401) {
                onUnauthorized();
                return;
            }
            setError(describeError(err));
        },
        [describeError, onUnauthorized],
    );

    const refresh = useCallback(async () => {
        if (!workflowId) return;
        setLoading(true);
        setError(null);
        try {
            const items = await listRuns(workflowId);
            setRuns(items);
        } catch (err) {
            handleError(err);
        } finally {
            setLoading(false);
        }
    }, [workflowId, handleError]);

    useEffect(() => {
        if (!workflowId) {
            setRuns([]);
            setDetail(null);
            setSelectedRunId(null);
            return;
        }
        void refresh();
    }, [workflowId, refresh]);

    const hasActive = runs.some(
        (run) => run.status === "pending" || run.status === "running",
    );
    useEffect(() => {
        if (!hasActive || !workflowId) return;
        const timer = window.setInterval(() => {
            void refresh();
        }, 2000);
        return () => window.clearInterval(timer);
    }, [hasActive, workflowId, refresh]);

    const loadDetail = useCallback(
        async (runId: number) => {
            if (!workflowId) return;
            setSelectedRunId(runId);
            try {
                setDetail(await getRun(workflowId, runId));
            } catch (err) {
                handleError(err);
            }
        },
        [workflowId, handleError],
    );

    const detailActive =
        detail?.run.status === "pending" || detail?.run.status === "running";
    useEffect(() => {
        if (!detailActive || !workflowId || !selectedRunId) return;
        const timer = window.setInterval(() => {
            void loadDetail(selectedRunId);
        }, 2000);
        return () => window.clearInterval(timer);
    }, [detailActive, workflowId, selectedRunId, loadDetail]);

    async function handleRun() {
        if (!workflowId) return;
        let payload: Record<string, JsonValue> = {};
        if (payloadText.trim() !== "") {
            try {
                const parsed = JSON.parse(payloadText) as unknown;
                if (
                    parsed === null ||
                    typeof parsed !== "object" ||
                    Array.isArray(parsed)
                ) {
                    throw new Error("payload must be an object");
                }
                payload = parsed as Record<string, JsonValue>;
            } catch {
                setPayloadError(t("build.runs.payloadInvalid"));
                return;
            }
        }
        setPayloadError(null);
        setError(null);
        setRunning(true);
        try {
            await runWorkflow(workflowId, payload);
            await refresh();
        } catch (err) {
            handleError(err);
        } finally {
            setRunning(false);
        }
    }

    async function copyWebhook() {
        if (!webhookUrl) return;
        try {
            await navigator.clipboard.writeText(webhookUrl);
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
        } catch {
            // Clipboard access can be denied; the URL stays selectable.
        }
    }

    return (
        <section className="flex max-h-[45vh] flex-col gap-2 overflow-y-auto border-t border-neutral-300 p-3 text-sm dark:border-neutral-700">
            <div className="flex items-center justify-between">
                <h2 className="font-medium">{t("build.runs.title")}</h2>
                <button
                    type="button"
                    onClick={() => void refresh()}
                    disabled={!workflowId || loading}
                    className="text-neutral-500 hover:text-neutral-900 disabled:opacity-40 dark:hover:text-white"
                >
                    {t("build.runs.refresh")}
                </button>
            </div>

            {hasWebhookTrigger && (
                <div className="flex flex-col gap-1">
                    <span className="text-xs font-medium text-neutral-500">
                        {t("build.runs.webhookUrl")}
                    </span>
                    {webhookUrl ? (
                        <div className="flex gap-1">
                            <input
                                readOnly
                                value={webhookUrl}
                                className="min-w-0 flex-1 border border-neutral-300 bg-transparent px-2 py-1 text-xs dark:border-neutral-700"
                            />
                            <button
                                type="button"
                                onClick={() => void copyWebhook()}
                                className="border border-neutral-300 px-2 py-1 text-xs dark:border-neutral-700"
                            >
                                {copied
                                    ? t("build.runs.copied")
                                    : t("build.runs.copy")}
                            </button>
                        </div>
                    ) : (
                        <p className="text-xs text-neutral-500">
                            {t("build.runs.webhookHint")}
                        </p>
                    )}
                </div>
            )}

            {!workflowId ? (
                <p className="text-neutral-500">{t("build.runs.saveFirst")}</p>
            ) : (
                <>
                    <div className="flex flex-col gap-1">
                        <label
                            htmlFor="run-payload"
                            className="text-xs font-medium text-neutral-500"
                        >
                            {t("build.runs.payload")}
                        </label>
                        <textarea
                            id="run-payload"
                            value={payloadText}
                            spellCheck={false}
                            onChange={(event) => {
                                setPayloadText(event.target.value);
                                setPayloadError(null);
                            }}
                            className="min-h-16 border border-neutral-300 bg-transparent px-2 py-1 font-mono text-xs dark:border-neutral-700"
                        />
                        {payloadError && (
                            <span className="text-xs text-red-600 dark:text-red-400">
                                {payloadError}
                            </span>
                        )}
                        <button
                            type="button"
                            onClick={() => void handleRun()}
                            disabled={!enabled || running}
                            className="self-start border border-neutral-300 px-2 py-1 text-xs disabled:opacity-40 dark:border-neutral-700"
                        >
                            {running
                                ? t("build.runs.running")
                                : t("build.runs.runNow")}
                        </button>
                        {!enabled && (
                            <p className="text-xs text-amber-600 dark:text-amber-400">
                                {t("build.runs.disabled")}
                            </p>
                        )}
                    </div>

                    {error && (
                        <p className="text-xs text-red-600 dark:text-red-400">
                            {error}
                        </p>
                    )}
                    {loading && runs.length === 0 && (
                        <p className="text-xs text-neutral-500">
                            {t("build.runs.loading")}
                        </p>
                    )}
                    {!loading && runs.length === 0 && (
                        <p className="text-neutral-500">
                            {t("build.runs.empty")}
                        </p>
                    )}
                    <div className="flex flex-col gap-1">
                        {runs.map((run) => (
                            <button
                                key={run.id}
                                type="button"
                                onClick={() => void loadDetail(run.id)}
                                className={`flex items-center justify-between border px-2 py-1 text-left text-xs ${
                                    selectedRunId === run.id
                                        ? "border-neutral-500"
                                        : "border-neutral-300 dark:border-neutral-700"
                                }`}
                            >
                                <span>#{run.id}</span>
                                <span className="text-neutral-500">
                                    {run.triggerSource}
                                </span>
                                <span className={statusClass(run.status)}>
                                    {t(`build.runs.status.${run.status}`)}
                                </span>
                                <span className="text-neutral-500">
                                    {dateFormat.format(new Date(run.createdAt))}
                                </span>
                            </button>
                        ))}
                    </div>

                    {detail && (
                        <div className="flex flex-col gap-2 border-t border-neutral-200 pt-2 dark:border-neutral-800">
                            <div className="flex items-center justify-between">
                                <span className="text-xs font-medium">
                                    {t("build.runs.steps")} · #{detail.run.id}
                                </span>
                                <span
                                    className={statusClass(detail.run.status)}
                                >
                                    {t(
                                        `build.runs.status.${detail.run.status}`,
                                    )}
                                </span>
                            </div>
                            {detail.run.error && (
                                <p className="text-xs text-red-600 dark:text-red-400">
                                    {detail.run.error}
                                </p>
                            )}
                            {detail.steps.length === 0 && (
                                <p className="text-xs text-neutral-500">
                                    {t("build.runs.noSteps")}
                                </p>
                            )}
                            {detail.steps.map((step) => (
                                <div
                                    key={step.id}
                                    className="flex flex-col gap-1 border border-neutral-200 p-2 text-xs dark:border-neutral-800"
                                >
                                    <div className="flex items-center justify-between">
                                        <span className="font-medium">
                                            {step.nodeRef} · {step.service}/
                                            {step.name}
                                        </span>
                                        <span
                                            className={
                                                step.status === "failed"
                                                    ? "text-red-600 dark:text-red-400"
                                                    : "text-emerald-600 dark:text-emerald-400"
                                            }
                                        >
                                            {t(
                                                `build.runs.stepStatus.${step.status}`,
                                            )}
                                        </span>
                                    </div>
                                    {step.error && (
                                        <p className="text-red-600 dark:text-red-400">
                                            {step.error}
                                        </p>
                                    )}
                                    <pre className="overflow-x-auto bg-neutral-100 p-1 text-[10px] dark:bg-neutral-900">
                                        {JSON.stringify(step.output, null, 2)}
                                    </pre>
                                </div>
                            ))}
                        </div>
                    )}
                </>
            )}
        </section>
    );
}
