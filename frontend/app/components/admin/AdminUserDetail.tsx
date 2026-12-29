import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useParams } from "react-router";
import {
    type AdminUserDetail as AdminUserDetailData,
    getAdminUser,
    listAdminUserWorkflows,
    setAdminUserDisabled,
} from "~/lib/api/admin";
import { ApiError } from "~/lib/api/request";
import type { WorkflowSummary } from "~/lib/workflow";

const cardClass =
    "w-full max-w-3xl flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

const secondaryButtonClass =
    "shrink-0 rounded-lg border border-neutral-300 px-3 py-1.5 text-sm font-medium hover:border-neutral-900 disabled:opacity-50 dark:border-neutral-700 dark:hover:border-white";

export default function AdminUserDetail() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const { id } = useParams();
    const userId = Number(id);
    const [user, setUser] = useState<AdminUserDetailData | null>(null);
    const [workflows, setWorkflows] = useState<WorkflowSummary[] | null>(null);
    const [error, setError] = useState("");
    const [actionError, setActionError] = useState("");
    const [pending, setPending] = useState(false);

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
        if (!Number.isInteger(userId) || userId <= 0) {
            setError("admin.userNotFound");
            return;
        }

        let cancelled = false;
        Promise.all([getAdminUser(userId), listAdminUserWorkflows(userId)])
            .then(([loadedUser, loadedWorkflows]) => {
                if (cancelled) {
                    return;
                }
                setUser(loadedUser);
                setWorkflows(loadedWorkflows);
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
                    setError("admin.userNotFound");
                    return;
                }
                setError("admin.error");
            });

        return () => {
            cancelled = true;
        };
    }, [handleUnauthorized, navigate, userId]);

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });
    const formatDate = (value?: string) =>
        !value || Number.isNaN(new Date(value).getTime())
            ? "—"
            : dateFormat.format(new Date(value));

    async function handleToggleDisabled() {
        if (!user || pending) {
            return;
        }
        setActionError("");
        setPending(true);
        try {
            const updated = await setAdminUserDisabled(user.id, !user.disabled);
            setUser((current) =>
                current
                    ? {
                          ...current,
                          ...updated,
                          linkedProviders: current.linkedProviders,
                      }
                    : current,
            );
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            if (err instanceof ApiError && err.status === 403) {
                setActionError(t("admin.forbidden"));
                return;
            }
            setActionError(
                err instanceof ApiError && err.message
                    ? `${t("admin.actionError")} (${err.message})`
                    : t("admin.actionError"),
            );
        } finally {
            setPending(false);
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

    if (!user || workflows === null) {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">{t("admin.loading")}</p>
            </div>
        );
    }

    return (
        <div className={cardClass}>
            <div className="flex flex-wrap items-start justify-between gap-4">
                <div className="flex min-w-0 flex-col gap-1">
                    <h2 className="truncate text-xl font-semibold">
                        {user.username}
                    </h2>
                    <p className="text-sm text-neutral-500">
                        {t("admin.accountId", { id: user.id })} ·{" "}
                        {t(`admin.roles.${user.role}`)}
                    </p>
                </div>
                <button
                    type="button"
                    disabled={pending}
                    onClick={() => void handleToggleDisabled()}
                    className={secondaryButtonClass}
                >
                    {pending
                        ? t("admin.saving")
                        : t(
                              user.disabled
                                  ? "admin.enableUser"
                                  : "admin.disableUser",
                          )}
                </button>
            </div>
            {actionError && (
                <p role="alert" className="text-sm text-red-600">
                    {actionError}
                </p>
            )}

            <dl className="flex flex-col gap-2 text-sm">
                <div className="flex justify-between gap-4 border-b border-neutral-200 pb-2 dark:border-neutral-800">
                    <dt className="text-neutral-500">
                        {t("admin.user.status")}
                    </dt>
                    <dd>
                        {t(user.disabled ? "admin.disabled" : "admin.active")}
                    </dd>
                </div>
                <div className="flex justify-between gap-4 border-b border-neutral-200 pb-2 dark:border-neutral-800">
                    <dt className="text-neutral-500">
                        {t("admin.user.created")}
                    </dt>
                    <dd>{formatDate(user.createdAt)}</dd>
                </div>
                {user.disabled && (
                    <div className="flex justify-between gap-4 border-b border-neutral-200 pb-2 dark:border-neutral-800">
                        <dt className="text-neutral-500">
                            {t("admin.user.disabledAt")}
                        </dt>
                        <dd>{formatDate(user.disabledAt)}</dd>
                    </div>
                )}
            </dl>

            <section className="flex flex-col gap-3 border-t border-neutral-200 pt-5 dark:border-neutral-800">
                <h3 className="text-sm font-semibold">
                    {t("admin.providers")}
                </h3>
                <p className="text-xs text-neutral-500">
                    {t("admin.noTokens")}
                </p>
                {user.linkedProviders.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("admin.noProviders")}
                    </p>
                ) : (
                    <ul className="flex flex-col gap-2 text-sm">
                        {user.linkedProviders.map((provider) => {
                            const label =
                                provider.id === "github"
                                    ? provider.username ||
                                      provider.email ||
                                      provider.providerUserId
                                    : provider.id === "google"
                                      ? provider.email ||
                                        provider.username ||
                                        provider.providerUserId
                                      : provider.providerUserId;
                            return (
                                <li
                                    key={`${provider.id}:${provider.providerUserId}`}
                                    className="flex flex-wrap items-center justify-between gap-2"
                                >
                                    <span className="font-medium">
                                        {provider.name}
                                    </span>
                                    <span className="font-mono text-xs text-neutral-500">
                                        {label}
                                    </span>
                                    <span className="text-xs text-neutral-500">
                                        {formatDate(provider.linkedAt)}
                                    </span>
                                </li>
                            );
                        })}
                    </ul>
                )}
            </section>

            <section className="flex flex-col gap-3 border-t border-neutral-200 pt-5 dark:border-neutral-800">
                <h3 className="text-sm font-semibold">
                    {t("admin.user.workflows")}
                </h3>
                {workflows.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("admin.user.noWorkflows")}
                    </p>
                ) : (
                    <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                        {workflows.map((workflow) => (
                            <li key={workflow.id}>
                                <Link
                                    to={`/admin/users/${user.id}/workflows/${workflow.id}`}
                                    className="flex flex-wrap items-center justify-between gap-3 py-2 text-sm hover:opacity-80"
                                >
                                    <span className="min-w-0 flex-1 truncate font-medium">
                                        {workflow.name.trim() ||
                                            t("workflows.untitled")}
                                    </span>
                                    <span className="text-xs text-neutral-500">
                                        {t(
                                            workflow.enabled
                                                ? "workflows.enabled"
                                                : "workflows.disabled",
                                        )}
                                    </span>
                                    <span className="text-xs text-neutral-500">
                                        {formatDate(workflow.updatedAt)}
                                    </span>
                                </Link>
                            </li>
                        ))}
                    </ul>
                )}
            </section>

            <Link
                to="/admin"
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
            >
                {t("admin.back")}
            </Link>
        </div>
    );
}
