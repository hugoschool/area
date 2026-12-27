import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import {
    getLinkedProviders,
    getProviders,
    installProvider,
    type LinkedProvider,
    linkProvider,
    type Provider,
    ProviderError,
    unlinkProvider,
} from "~/lib/api/providers";
import { getCurrentUser, type User, UserError } from "~/lib/api/users";

const cardClass =
    "w-full max-w-sm flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

const linkButtonClass =
    "shrink-0 rounded-lg bg-neutral-900 px-3 py-1.5 text-xs font-medium text-white hover:bg-neutral-700 disabled:opacity-50 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200";

const unlinkButtonClass =
    "shrink-0 rounded-lg border border-neutral-300 px-3 py-1.5 text-xs font-medium hover:border-red-500 hover:text-red-600 disabled:opacity-50 dark:border-neutral-700 dark:hover:border-red-400 dark:hover:text-red-400";

const installButtonClass =
    "shrink-0 rounded-lg border border-neutral-300 px-3 py-1.5 text-xs font-medium hover:bg-neutral-100 disabled:opacity-50 dark:border-neutral-700 dark:hover:bg-neutral-800";

type PendingProviderAction = {
    providerId: string;
    action: "link" | "unlink" | "install";
};

export default function Profile() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const [user, setUser] = useState<User | null>(null);
    const [providers, setProviders] = useState<Provider[] | null>(null);
    const [linkedProviders, setLinkedProviders] = useState<
        LinkedProvider[] | null
    >(null);
    const [error, setError] = useState("");
    const [providersError, setProvidersError] = useState("");
    const [providerActionError, setProviderActionError] = useState("");
    const [pendingAction, setPendingAction] =
        useState<PendingProviderAction | null>(null);

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }

        let cancelled = false;
        getCurrentUser(token)
            .then((me) => {
                if (!cancelled) {
                    setUser(me);
                }
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof UserError && err.status === 401) {
                    localStorage.removeItem("token");
                    navigate("/login", { replace: true });
                    return;
                }
                setError("profile.error");
            });

        Promise.all([getProviders(), getLinkedProviders(token)])
            .then(([available, linked]) => {
                if (!cancelled) {
                    setProviders(available);
                    setLinkedProviders(linked);
                }
            })
            .catch((err) => {
                if (cancelled) {
                    return;
                }
                if (err instanceof ProviderError && err.status === 401) {
                    localStorage.removeItem("token");
                    navigate("/login", { replace: true });
                    return;
                }
                setProvidersError("profile.providersError");
            });

        return () => {
            cancelled = true;
        };
    }, [navigate]);

    function handleUnauthorized() {
        localStorage.removeItem("token");
        navigate("/login", { replace: true });
    }

    function handleLogout() {
        localStorage.removeItem("token");
        navigate("/login", { replace: true });
    }

    async function handleLink(provider: Provider) {
        setProviderActionError("");
        const token = localStorage.getItem("token");
        if (!token) {
            handleUnauthorized();
            return;
        }

        setPendingAction({ providerId: provider.id, action: "link" });
        try {
            const url = await linkProvider(token, provider.id);
            window.location.assign(url);
        } catch (err) {
            if (err instanceof ProviderError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setProviderActionError("profile.linkError");
        } finally {
            setPendingAction(null);
        }
    }

    async function handleInstall(provider: Provider) {
        setProviderActionError("");
        const token = localStorage.getItem("token");
        if (!token) {
            handleUnauthorized();
            return;
        }

        setPendingAction({ providerId: provider.id, action: "install" });
        try {
            const url = await installProvider(token, provider.id);
            window.location.assign(url);
        } catch (err) {
            if (err instanceof ProviderError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setProviderActionError("profile.installError");
        } finally {
            setPendingAction(null);
        }
    }

    async function handleUnlink(provider: Provider) {
        setProviderActionError("");
        const token = localStorage.getItem("token");
        if (!token) {
            handleUnauthorized();
            return;
        }

        setPendingAction({ providerId: provider.id, action: "unlink" });
        try {
            await unlinkProvider(token, provider.id);
            setLinkedProviders((current) =>
                current
                    ? current.filter((linked) => linked.id !== provider.id)
                    : current,
            );
        } catch (err) {
            if (err instanceof ProviderError && err.status === 401) {
                handleUnauthorized();
                return;
            }
            setProviderActionError("profile.unlinkError");
        } finally {
            setPendingAction(null);
        }
    }

    if (error) {
        return (
            <p role="alert" className="text-sm text-red-600">
                {t(error)}
            </p>
        );
    }

    if (!user) {
        return <p className="text-neutral-500">{t("profile.loading")}</p>;
    }

    const memberSince = Number.isNaN(user.createdAt.getTime())
        ? "—"
        : user.createdAt.toLocaleDateString(
              i18n.resolvedLanguage ?? i18n.language,
              { year: "numeric", month: "long", day: "numeric" },
          );

    const providerList =
        providers?.filter((provider) => provider.auth === "oauth2") ?? [];
    const providerActionPending = pendingAction !== null;
    const linkedByProvider = new Map(
        (linkedProviders ?? []).map(
            (provider) => [provider.id, provider] as const,
        ),
    );

    return (
        <div className={cardClass}>
            <div className="flex flex-col items-center gap-3 text-center">
                <div
                    aria-hidden="true"
                    className="flex h-20 w-20 items-center justify-center rounded-full bg-neutral-900 text-3xl font-semibold uppercase text-white dark:bg-white dark:text-neutral-900"
                >
                    {user.username.charAt(0)}
                </div>
                <div>
                    <h2 className="text-xl font-semibold">{user.username}</h2>
                    <p className="text-sm text-neutral-500">
                        {t("profile.title")}
                    </p>
                </div>
            </div>
            <dl className="flex flex-col gap-3 text-sm">
                <div className="flex justify-between gap-4 border-b border-neutral-200 pb-3 dark:border-neutral-800">
                    <dt className="text-neutral-500">
                        {t("profile.memberSince")}
                    </dt>
                    <dd className="font-medium">{memberSince}</dd>
                </div>
                <div className="flex justify-between gap-4">
                    <dt className="text-neutral-500">
                        {t("profile.accountId")}
                    </dt>
                    <dd className="font-mono">#{user.id}</dd>
                </div>
            </dl>
            <section className="flex flex-col gap-3 border-t border-neutral-200 pt-6 dark:border-neutral-800">
                <h3 className="text-sm font-semibold">
                    {t("profile.providers")}
                </h3>
                {providersError ? (
                    <p role="alert" className="text-sm text-red-600">
                        {t(providersError)}
                    </p>
                ) : providers === null || linkedProviders === null ? (
                    <p className="text-sm text-neutral-500">
                        {t("profile.providersLoading")}
                    </p>
                ) : providerList.length === 0 ? (
                    <p className="text-sm text-neutral-500">
                        {t("profile.noProviders")}
                    </p>
                ) : (
                    <ul className="flex flex-col gap-3">
                        {providerList.map((provider) => {
                            const linked = linkedByProvider.get(provider.id);
                            const pendingKind =
                                pendingAction?.providerId === provider.id
                                    ? pendingAction.action
                                    : null;
                            const canLink =
                                provider.configured || linked !== undefined;
                            const canInstall =
                                provider.installable && provider.configured;

                            return (
                                <li
                                    key={provider.id}
                                    className="flex items-center gap-3"
                                >
                                    <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-neutral-200 bg-neutral-50 text-neutral-900 dark:border-neutral-800 dark:bg-neutral-900 dark:text-white">
                                        <ProviderIcon
                                            providerId={provider.id}
                                        />
                                    </span>
                                    <div className="flex min-w-0 flex-1 flex-col">
                                        <span className="text-sm font-medium">
                                            {provider.name}
                                        </span>
                                        <span className="truncate text-xs text-neutral-500">
                                            {linked
                                                ? t("profile.linkedAs", {
                                                      id: linked.providerUserId,
                                                  })
                                                : provider.description}
                                        </span>
                                    </div>
                                    {canLink || canInstall ? (
                                        <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">
                                            {canLink && (
                                                <button
                                                    type="button"
                                                    disabled={
                                                        providerActionPending
                                                    }
                                                    aria-label={`${t(
                                                        linked
                                                            ? "profile.unlink"
                                                            : "profile.link",
                                                    )} ${provider.name}`}
                                                    onClick={() =>
                                                        linked
                                                            ? handleUnlink(
                                                                  provider,
                                                              )
                                                            : handleLink(
                                                                  provider,
                                                              )
                                                    }
                                                    className={
                                                        linked
                                                            ? unlinkButtonClass
                                                            : linkButtonClass
                                                    }
                                                >
                                                    {pendingKind ===
                                                    (linked ? "unlink" : "link")
                                                        ? t(
                                                              linked
                                                                  ? "profile.unlinking"
                                                                  : "profile.linking",
                                                          )
                                                        : t(
                                                              linked
                                                                  ? "profile.unlink"
                                                                  : "profile.link",
                                                          )}
                                                </button>
                                            )}
                                            {canInstall && (
                                                <button
                                                    type="button"
                                                    disabled={
                                                        providerActionPending
                                                    }
                                                    aria-label={`${t(
                                                        "profile.installBot",
                                                    )} ${provider.name}`}
                                                    onClick={() =>
                                                        handleInstall(provider)
                                                    }
                                                    className={
                                                        installButtonClass
                                                    }
                                                >
                                                    {pendingKind === "install"
                                                        ? t(
                                                              "profile.installingBot",
                                                          )
                                                        : t(
                                                              "profile.installBot",
                                                          )}
                                                </button>
                                            )}
                                        </div>
                                    ) : (
                                        <span className="shrink-0 text-xs text-neutral-500">
                                            {t("profile.notConfigured")}
                                        </span>
                                    )}
                                </li>
                            );
                        })}
                    </ul>
                )}
                {providerActionError && (
                    <p role="alert" className="text-sm text-red-600">
                        {t(providerActionError)}
                    </p>
                )}
            </section>
            <Link
                to="/profile/workflow"
                className="rounded-lg border border-neutral-300 py-2 text-center font-medium hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800"
            >
                {t("profile.workflows")}
            </Link>
            {user.role === "admin" && (
                <Link
                    to="/admin"
                    className="rounded-lg border border-neutral-300 py-2 text-center font-medium hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800"
                >
                    {t("profile.admin")}
                </Link>
            )}
            <button
                type="button"
                onClick={handleLogout}
                className="rounded-lg bg-neutral-900 py-2 font-medium text-white hover:bg-neutral-700 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200"
            >
                {t("profile.logout")}
            </button>
        </div>
    );
}

function ProviderIcon({ providerId }: { providerId: string }) {
    if (providerId === "github") {
        return (
            <svg
                aria-hidden="true"
                viewBox="0 0 24 24"
                className="h-5 w-5 fill-current"
            >
                <path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12" />
            </svg>
        );
    }

    return (
        <span aria-hidden="true" className="text-sm font-semibold uppercase">
            {providerId.charAt(0)}
        </span>
    );
}
