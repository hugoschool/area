import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "~/lib/api/request";
import {
    getRun,
    getWorkflow,
    listRuns,
    patchWorkflow,
} from "~/lib/api/workflows";
import type { RunDetail, WorkflowRun, WorkflowView } from "~/lib/workflow";
import RunHistory from "./RunHistory";

const cardClass =
    "flex w-full flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-5 shadow-sm dark:border-neutral-800 dark:bg-neutral-950 sm:p-6";

export default function WorkflowDetail() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { id } = useParams();
    const workflowId = Number(id);

    const [workflow, setWorkflow] = useState<WorkflowView | null>(null);
    const [runs, setRuns] = useState<WorkflowRun[] | null>(null);
    const [detail, setDetail] = useState<RunDetail | null>(null);
    const [selectedRunId, setSelectedRunId] = useState<number | null>(null);
    const [error, setError] = useState("");
    const [logsError, setLogsError] = useState("");
    const [toggleError, setToggleError] = useState("");
    const [savingToggle, setSavingToggle] = useState(false);

    const handleUnauthorized = useCallback(() => {
        localStorage.removeItem("token");
        navigate("/login", { replace: true });
    }, [navigate]);

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }
        if (!Number.isInteger(workflowId) || workflowId <= 0) {
            setError("workflows.detail.notFound");
            return;
        }

        let cancelled = false;
        getWorkflow(workflowId)
            .then((view) => {
                if (!cancelled) {
                    setWorkflow(view);
                }
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ApiError && err.status === 401) {
                    handleUnauthorized();
                    return;
                }
                setError(
                    err instanceof ApiError && err.status === 404
                        ? "workflows.detail.notFound"
                        : "workflows.detail.error",
                );
            });

        return () => {
            cancelled = true;
        };
    }, [workflowId, handleUnauthorized, navigate]);

    const refreshRuns = useCallback(async () => {
        try {
            const items = await listRuns(workflowId);
            setRuns(items);
            setLogsError("");
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setLogsError("workflows.detail.logsError");
        }
    }, [workflowId, handleUnauthorized]);

    useEffect(() => {
        if (!Number.isInteger(workflowId) || workflowId <= 0) {
            return;
        }
        void refreshRuns();
    }, [workflowId, refreshRuns]);

    const hasActive = (runs ?? []).some(
        (run) => run.status === "pending" || run.status === "running",
    );
    useEffect(() => {
        if (!hasActive) {
            return;
        }
        const timer = window.setInterval(() => {
            void refreshRuns();
        }, 2000);
        return () => window.clearInterval(timer);
    }, [hasActive, refreshRuns]);

    const detailActive =
        detail?.run.status === "pending" || detail?.run.status === "running";
    useEffect(() => {
        if (!detailActive || !selectedRunId) {
            return;
        }
        const timer = window.setInterval(() => {
            getRun(workflowId, selectedRunId)
                .then((result) => setDetail(result))
                .catch(() => undefined);
        }, 2000);
        return () => window.clearInterval(timer);
    }, [detailActive, workflowId, selectedRunId]);

    async function handleToggle() {
        if (!workflow || savingToggle) {
            return;
        }
        setToggleError("");
        setSavingToggle(true);
        try {
            const updated = await patchWorkflow(workflow.id, {
                enabled: !workflow.enabled,
            });
            setWorkflow(updated);
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setToggleError("workflows.detail.toggleError");
        } finally {
            setSavingToggle(false);
        }
    }

    async function loadDetail(runId: number) {
        setSelectedRunId(runId);
        try {
            setDetail(await getRun(workflowId, runId));
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setLogsError("workflows.detail.logsError");
        }
    }

    if (error) {
        return (
            <div className={cardClass}>
                <p role="alert" className="text-sm text-red-600">
                    {t(error)}
                </p>
                <Link
                    to="/profile/workflow"
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("workflows.detail.back")}
                </Link>
            </div>
        );
    }

    if (!workflow) {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">
                    {t("workflows.detail.loading")}
                </p>
            </div>
        );
    }

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });
    const formatDate = (value: string) =>
        Number.isNaN(new Date(value).getTime())
            ? "—"
            : dateFormat.format(new Date(value));

    return (
        <div className={cardClass}>
            <div className="flex flex-col gap-4">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex min-w-0 flex-1 flex-col gap-1">
                        <h2 className="break-words text-xl font-semibold">
                            {workflow.name.trim() || t("workflows.untitled")}
                        </h2>
                        <p className="text-sm text-neutral-500">
                            {t(
                                workflow.enabled
                                    ? "workflows.enabled"
                                    : "workflows.disabled",
                            )}
                        </p>
                    </div>
                    <div className="flex w-full flex-wrap gap-2 sm:w-auto">
                        <Link
                            to={`/build?id=${workflow.id}`}
                            className="inline-flex min-h-11 flex-1 items-center justify-center rounded-lg bg-neutral-900 px-4 py-2 text-sm font-medium text-white hover:bg-neutral-700 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200 sm:flex-none"
                        >
                            {t("workflows.detail.edit")}
                        </Link>
                        <button
                            type="button"
                            onClick={() => void handleToggle()}
                            disabled={savingToggle}
                            className={`inline-flex min-h-11 flex-1 items-center justify-center rounded-lg px-3 py-2 text-sm font-medium disabled:opacity-50 sm:flex-none ${
                                workflow.enabled
                                    ? "border border-neutral-300 hover:border-red-500 hover:text-red-600 dark:border-neutral-700 dark:hover:border-red-400 dark:hover:text-red-400"
                                    : "border border-neutral-300 hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800"
                            }`}
                        >
                            {savingToggle
                                ? t("workflows.detail.saving")
                                : t(
                                      workflow.enabled
                                          ? "workflows.detail.deactivate"
                                          : "workflows.detail.activate",
                                  )}
                        </button>
                    </div>
                </div>
                {toggleError && (
                    <p role="alert" className="text-sm text-red-600">
                        {t(toggleError)}
                    </p>
                )}
                <dl className="grid gap-3 border-t border-neutral-200 pt-4 text-sm dark:border-neutral-800 sm:grid-cols-3">
                    <div className="flex flex-col gap-0.5">
                        <dt className="text-xs text-neutral-500">
                            {t("workflows.detail.created")}
                        </dt>
                        <dd>{formatDate(workflow.createdAt)}</dd>
                    </div>
                    <div className="flex flex-col gap-0.5">
                        <dt className="text-xs text-neutral-500">
                            {t("workflows.detail.updated")}
                        </dt>
                        <dd>{formatDate(workflow.updatedAt)}</dd>
                    </div>
                    <div className="flex flex-col gap-0.5">
                        <dt className="text-xs text-neutral-500">
                            {t("workflows.detail.nodes")}
                        </dt>
                        <dd>{workflow.nodes.length}</dd>
                    </div>
                </dl>
                <Link
                    to="/profile/workflow"
                    className="self-start text-sm text-neutral-500 underline underline-offset-4 hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("workflows.detail.back")}
                </Link>
            </div>

            <RunHistory
                runs={runs}
                detail={detail}
                selectedRunId={selectedRunId}
                error={logsError}
                onRefresh={() => void refreshRuns()}
                onSelectRun={(run) => void loadDetail(run.id)}
            />
        </div>
    );
}
