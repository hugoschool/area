import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { getCurrentUser, type User, UserError } from "~/lib/api/users";

const cardClass =
    "w-full max-w-sm flex flex-col gap-6 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

export default function Profile() {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const [user, setUser] = useState<User | null>(null);
    const [error, setError] = useState("");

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

        return () => {
            cancelled = true;
        };
    }, [navigate]);

    function handleLogout() {
        localStorage.removeItem("token");
        navigate("/login", { replace: true });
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
