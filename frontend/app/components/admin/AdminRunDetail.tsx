import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import {
    getAdminUserRun,
    getAdminUserWorkflow,
    listAdminUserRuns,
} from "~/lib/api/admin";
import { ApiError } from "~/lib/api/request";
import type { RunDetail, WorkflowRun, WorkflowView } from "~/lib/workflow";
import RunHistory from "../RunHistory";

const cardClass =
    "w-full max-w-3xl flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

export default function AdminRunDetail() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { id, workflowId: workflowIdParam, runId: runIdParam } = useParams();
    const userId = Number(id);
    const workflowId = Number(workflowIdParam);
    const runId = Number(runIdParam);
    const [workflow, setWorkflow] = useState<WorkflowView | null>(null);
    const [runs, setRuns] = useState<WorkflowRun[] | null>(null);
    const [detail, setDetail] = useState<RunDetail | null>(null);
    const [error, setError] = useState("");
    const [logsError, setLogsError] = useState("");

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

        setWorkflow(null);
        setRuns(null);
        setDetail(null);
        setError("");
        setLogsError("");

        if (
            !Number.isInteger(userId) ||
            userId <= 0 ||
            !Number.isInteger(workflowId) ||
            workflowId <= 0 ||
            !Number.isInteger(runId) ||
            runId <= 0
        ) {
            setError("admin.runNotFound");
            return;
        }

        let cancelled = false;
        Promise.all([
            getAdminUserWorkflow(userId, workflowId),
            listAdminUserRuns(userId, workflowId),
            getAdminUserRun(userId, workflowId, runId),
        ])
            .then(([loadedWorkflow, loadedRuns, loadedDetail]) => {
                if (cancelled) {
                    return;
                }
                setWorkflow(loadedWorkflow);
                setRuns(loadedRuns);
                setDetail(loadedDetail);
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ApiError && err.status === 401) {
                    handleUnauthorized();
                    return;
                }
                if (err instanceof ApiError && err.status === 403) {
                    setError("admin.forbidden");
                    return;
                }
                if (err instanceof ApiError && err.status === 404) {
                    setError("admin.runNotFound");
                    return;
                }
                setError("admin.error");
            });

        return () => {
            cancelled = true;
        };
    }, [handleUnauthorized, navigate, runId, userId, workflowId]);

    async function refreshRuns() {
        setLogsError("");
        try {
            setRuns(await listAdminUserRuns(userId, workflowId));
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            if (err instanceof ApiError && err.status === 403) {
                setLogsError("admin.forbidden");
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
                    to="/admin"
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("admin.back")}
                </Link>
            </div>
        );
    }

    if (!workflow || !detail) {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">{t("admin.loading")}</p>
            </div>
        );
    }

    return (
        <div className={cardClass}>
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="flex min-w-0 flex-col gap-1">
                    <h2 className="text-xl font-semibold">
                        {t("admin.executionRecord")} #{runId}
                    </h2>
                    <p className="text-sm text-neutral-500">
                        {workflow.name.trim() || t("workflows.untitled")}
                    </p>
                </div>
                <Link
                    to={`/admin/users/${userId}/workflows/${workflowId}`}
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("admin.backWorkflow")}
                </Link>
            </div>

            <RunHistory
                runs={runs}
                detail={detail}
                selectedRunId={runId}
                error={logsError}
                title={t("admin.executionRecords")}
                onRefresh={() => void refreshRuns()}
                runHref={(run) =>
                    `/admin/users/${userId}/workflows/${workflowId}/runs/${run.id}`
                }
            />
        </div>
    );
}
