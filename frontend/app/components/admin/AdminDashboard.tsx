import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import {
    type AdminAuditLog,
    type AdminService,
    type AdminUser,
    listAdminAuditLogs,
    listAdminServices,
    listAdminUsers,
    setAdminServiceDisabled,
    setAdminUserDisabled,
} from "~/lib/api/admin";
import { ApiError } from "~/lib/api/request";

const panelClass =
    "flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-6 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

const secondaryButtonClass =
    "shrink-0 rounded-lg border border-neutral-300 px-3 py-1.5 text-xs font-medium hover:border-neutral-900 disabled:opacity-50 dark:border-neutral-700 dark:hover:border-white";

function badgeClass(disabled: boolean): string {
    return disabled
        ? "shrink-0 rounded-full bg-red-100 px-2 py-0.5 text-xs font-medium text-red-700 dark:bg-red-900/40 dark:text-red-300"
        : "shrink-0 rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/40 dark:text-green-300";
}

export default function AdminDashboard() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const [users, setUsers] = useState<AdminUser[] | null>(null);
    const [services, setServices] = useState<AdminService[] | null>(null);
    const [auditLogs, setAuditLogs] = useState<AdminAuditLog[] | null>(null);
    const [loadError, setLoadError] = useState("");
    const [actionError, setActionError] = useState("");
    const [pending, setPending] = useState<string | null>(null);
    const [reloadKey, setReloadKey] = useState(0);

    const handleFailure = useCallback(
        (err: unknown, fallback: string) => {
            if (err instanceof ApiError && err.status === 401) {
                localStorage.removeItem("token");
                navigate("/login", { replace: true });
                return;
            }
            if (err instanceof ApiError && err.status === 403) {
                setLoadError("admin.forbidden");
                return;
            }
            setLoadError(fallback);
        },
        [navigate],
    );

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }

        let cancelled = false;
        const currentReload = reloadKey;
        setLoadError("");
        Promise.all([
            listAdminUsers(),
            listAdminServices(),
            listAdminAuditLogs(),
        ])
            .then(([loadedUsers, loadedServices, loadedAuditLogs]) => {
                if (cancelled || currentReload !== reloadKey) {
                    return;
                }
                setUsers(loadedUsers);
                setServices(loadedServices);
                setAuditLogs(loadedAuditLogs);
            })
            .catch((err) => {
                if (!cancelled && currentReload === reloadKey) {
                    handleFailure(err, "admin.error");
                }
            });

        return () => {
            cancelled = true;
        };
    }, [handleFailure, navigate, reloadKey]);

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "medium",
        timeStyle: "short",
    });
    const formatDate = (value: string) =>
        Number.isNaN(new Date(value).getTime())
            ? "—"
            : dateFormat.format(new Date(value));

    async function toggleUser(user: AdminUser) {
        setActionError("");
        setPending(`user:${user.id}`);
        try {
            const updated = await setAdminUserDisabled(user.id, !user.disabled);
            setUsers((current) =>
                current
                    ? current.map((item) =>
                          item.id === updated.id ? updated : item,
                      )
                    : current,
            );
            setAuditLogs(await listAdminAuditLogs());
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                localStorage.removeItem("token");
                navigate("/login", { replace: true });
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
            setPending(null);
        }
    }

    async function toggleService(service: AdminService) {
        setActionError("");
        setPending(`service:${service.id}`);
        try {
            const updated = await setAdminServiceDisabled(
                service.id,
                !service.disabled,
            );
            setServices((current) =>
                current
                    ? current.map((item) =>
                          item.id === updated.id ? updated : item,
                      )
                    : current,
            );
            setAuditLogs(await listAdminAuditLogs());
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                localStorage.removeItem("token");
                navigate("/login", { replace: true });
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
            setPending(null);
        }
    }

    async function refreshAuditLogs() {
        setActionError("");
        setPending("audit");
        try {
            setAuditLogs(await listAdminAuditLogs());
        } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
                localStorage.removeItem("token");
                navigate("/login", { replace: true });
                return;
            }
            setActionError(
                err instanceof ApiError && err.status === 403
                    ? t("admin.forbidden")
                    : t("admin.auditError"),
            );
        } finally {
            setPending(null);
        }
    }

    return (
        <div className="flex w-full max-w-5xl flex-col gap-6">
            <div className="flex flex-col gap-1 text-center">
                <h2 className="text-xl font-semibold">{t("admin.title")}</h2>
                <p className="text-sm text-neutral-500">
                    {t("admin.subtitle")}
                </p>
            </div>

            {actionError && (
                <p role="alert" className="text-sm text-red-600">
                    {actionError}
                </p>
            )}

            {loadError ? (
                <div className={panelClass}>
                    <p role="alert" className="text-sm text-red-600">
                        {t(loadError)}
                    </p>
                    <button
                        type="button"
                        onClick={() => setReloadKey((value) => value + 1)}
                        className={secondaryButtonClass}
                    >
                        {t("admin.retry")}
                    </button>
                </div>
            ) : (
                <>
                    <section
                        aria-labelledby="admin-users-heading"
                        className={panelClass}
                    >
                        <h3
                            id="admin-users-heading"
                            className="text-lg font-semibold"
                        >
                            {t("admin.users")}
                        </h3>
                        {users === null ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.loading")}
                            </p>
                        ) : users.length === 0 ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.noUsers")}
                            </p>
                        ) : (
                            <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                                {users.map((user) => (
                                    <li
                                        key={user.id}
                                        className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm"
                                    >
                                        <div className="flex min-w-0 flex-1 flex-col">
                                            <Link
                                                to={`/admin/users/${user.id}`}
                                                className="font-medium underline-offset-2 hover:underline"
                                            >
                                                {user.username}
                                            </Link>
                                            <span className="text-xs text-neutral-500">
                                                {t("admin.accountId", {
                                                    id: user.id,
                                                })}{" "}
                                                ·{" "}
                                                {t(`admin.roles.${user.role}`)}
                                            </span>
                                        </div>
                                        <span
                                            className={badgeClass(
                                                user.disabled,
                                            )}
                                        >
                                            {t(
                                                user.disabled
                                                    ? "admin.disabled"
                                                    : "admin.active",
                                            )}
                                        </span>
                                        <button
                                            type="button"
                                            aria-label={`${t(
                                                user.disabled
                                                    ? "admin.enable"
                                                    : "admin.disable",
                                            )} ${user.username}`}
                                            disabled={
                                                pending === `user:${user.id}`
                                            }
                                            onClick={() =>
                                                void toggleUser(user)
                                            }
                                            className={secondaryButtonClass}
                                        >
                                            {pending === `user:${user.id}`
                                                ? t("admin.saving")
                                                : t(
                                                      user.disabled
                                                          ? "admin.enable"
                                                          : "admin.disable",
                                                  )}
                                        </button>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>

                    <section
                        aria-labelledby="admin-services-heading"
                        className={panelClass}
                    >
                        <h3
                            id="admin-services-heading"
                            className="text-lg font-semibold"
                        >
                            {t("admin.services")}
                        </h3>
                        {services === null ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.loading")}
                            </p>
                        ) : services.length === 0 ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.noServices")}
                            </p>
                        ) : (
                            <ul className="flex flex-col divide-y divide-neutral-200 dark:divide-neutral-800">
                                {services.map((service) => (
                                    <li
                                        key={service.id}
                                        className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm"
                                    >
                                        <div className="flex min-w-0 flex-1 flex-col">
                                            <span className="font-medium">
                                                {service.name}
                                            </span>
                                            <span className="text-xs text-neutral-500">
                                                {service.id} ·{" "}
                                                {service.description}
                                            </span>
                                            {!service.configured && (
                                                <span className="text-xs text-amber-600 dark:text-amber-400">
                                                    {t("admin.notConfigured")}
                                                </span>
                                            )}
                                        </div>
                                        <span
                                            className={badgeClass(
                                                service.disabled,
                                            )}
                                        >
                                            {t(
                                                service.disabled
                                                    ? "admin.disabled"
                                                    : "admin.active",
                                            )}
                                        </span>
                                        <button
                                            type="button"
                                            aria-label={`${t(
                                                service.disabled
                                                    ? "admin.enable"
                                                    : "admin.disable",
                                            )} ${service.name}`}
                                            disabled={
                                                pending ===
                                                `service:${service.id}`
                                            }
                                            onClick={() =>
                                                void toggleService(service)
                                            }
                                            className={secondaryButtonClass}
                                        >
                                            {pending === `service:${service.id}`
                                                ? t("admin.saving")
                                                : t(
                                                      service.disabled
                                                          ? "admin.enable"
                                                          : "admin.disable",
                                                  )}
                                        </button>
                                    </li>
                                ))}
                            </ul>
                        )}
                    </section>

                    <section
                        aria-labelledby="admin-audit-heading"
                        className={panelClass}
                    >
                        <div className="flex items-center justify-between gap-3">
                            <h3
                                id="admin-audit-heading"
                                className="text-lg font-semibold"
                            >
                                {t("admin.audit.title")}
                            </h3>
                            <button
                                type="button"
                                disabled={pending === "audit"}
                                onClick={() => void refreshAuditLogs()}
                                className={secondaryButtonClass}
                            >
                                {pending === "audit"
                                    ? t("admin.saving")
                                    : t("admin.refresh")}
                            </button>
                        </div>
                        {auditLogs === null ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.loading")}
                            </p>
                        ) : auditLogs.length === 0 ? (
                            <p className="text-sm text-neutral-500">
                                {t("admin.audit.empty")}
                            </p>
                        ) : (
                            <div className="overflow-x-auto">
                                <table className="w-full text-left text-sm">
                                    <thead className="text-xs uppercase text-neutral-500">
                                        <tr>
                                            <th className="py-2 pr-3">
                                                {t("admin.audit.time")}
                                            </th>
                                            <th className="py-2 pr-3">
                                                {t("admin.audit.actor")}
                                            </th>
                                            <th className="py-2 pr-3">
                                                {t("admin.audit.action")}
                                            </th>
                                            <th className="py-2 pr-3">
                                                {t("admin.audit.target")}
                                            </th>
                                            <th className="py-2">
                                                {t("admin.audit.details")}
                                            </th>
                                        </tr>
                                    </thead>
                                    <tbody className="divide-y divide-neutral-200 dark:divide-neutral-800">
                                        {auditLogs.map((entry) => (
                                            <tr key={entry.id}>
                                                <td className="whitespace-nowrap py-2 pr-3 text-neutral-500">
                                                    <time
                                                        dateTime={
                                                            entry.createdAt
                                                        }
                                                    >
                                                        {formatDate(
                                                            entry.createdAt,
                                                        )}
                                                    </time>
                                                </td>
                                                <td className="py-2 pr-3">
                                                    {entry.actorUsername}
                                                    {entry.actorUserId > 0
                                                        ? ` (#${entry.actorUserId})`
                                                        : ""}
                                                </td>
                                                <td className="py-2 pr-3">
                                                    <code className="text-xs">
                                                        {entry.action}
                                                    </code>
                                                </td>
                                                <td className="py-2 pr-3">
                                                    {entry.targetType ===
                                                    "user" ? (
                                                        <Link
                                                            to={`/admin/users/${entry.targetId}`}
                                                            className="underline"
                                                        >
                                                            {`${entry.targetType} #${entry.targetId}`}
                                                        </Link>
                                                    ) : (
                                                        <span>
                                                            {`${entry.targetType} ${entry.targetId}`}
                                                        </span>
                                                    )}
                                                </td>
                                                <td className="py-2">
                                                    {Object.keys(entry.details)
                                                        .length > 0 ? (
                                                        <code className="text-xs">
                                                            {JSON.stringify(
                                                                entry.details,
                                                            )}
                                                        </code>
                                                    ) : (
                                                        "—"
                                                    )}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}
                    </section>
                </>
            )}
        </div>
    );
}
