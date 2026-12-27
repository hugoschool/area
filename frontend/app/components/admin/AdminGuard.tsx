import { type ReactNode, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { getCurrentUser, UserError } from "~/lib/api/users";

type AccessState = "loading" | "allowed" | "forbidden" | "error";

const cardClass =
    "w-full max-w-2xl flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

export default function AdminGuard({ children }: { children: ReactNode }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [state, setState] = useState<AccessState>("loading");

    useEffect(() => {
        const token = localStorage.getItem("token");
        if (!token) {
            navigate("/login", { replace: true });
            return;
        }

        let cancelled = false;
        getCurrentUser(token)
            .then((user) => {
                if (cancelled) {
                    return;
                }
                if (user.role !== "admin") {
                    setState("forbidden");
                    return;
                }
                setState("allowed");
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
                setState("error");
            });

        return () => {
            cancelled = true;
        };
    }, [navigate]);

    if (state === "loading") {
        return (
            <div className={cardClass}>
                <p className="text-sm text-neutral-500">{t("admin.loading")}</p>
            </div>
        );
    }

    if (state === "forbidden" || state === "error") {
        return (
            <div className={cardClass}>
                <p role="alert" className="text-sm text-red-600">
                    {t(
                        state === "forbidden"
                            ? "admin.forbidden"
                            : "admin.error",
                    )}
                </p>
                <Link
                    to="/profile"
                    className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("admin.backProfile")}
                </Link>
            </div>
        );
    }

    return <>{children}</>;
}
