import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import { exchangeLoginCode } from "~/lib/api/auth";

export function meta() {
    return [
        { title: "AREA | Sign in" },
        { name: "description", content: "Completing sign in" },
    ];
}

export default function AuthCallbackPage() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [searchParams] = useSearchParams();
    const code = searchParams.get("code") ?? "";
    const [error, setError] = useState(false);
    const started = useRef(false);
    const active = useRef(false);

    useEffect(() => {
        active.current = true;
        if (started.current) {
            return () => {
                active.current = false;
            };
        }
        started.current = true;
        if (!code) {
            setError(true);
            return () => {
                active.current = false;
            };
        }

        exchangeLoginCode(code)
            .then(({ token }) => {
                if (!active.current) {
                    return;
                }
                localStorage.setItem("token", token);
                navigate("/profile", { replace: true });
            })
            .catch(() => {
                if (active.current) {
                    setError(true);
                }
            });
        return () => {
            active.current = false;
        };
    }, [code, navigate]);

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <h1 className="font-bold text-6xl">AREA</h1>
            {error ? (
                <div className="flex flex-col items-center gap-4">
                    <p role="alert" className="text-sm text-red-600">
                        {t("auth.callback.error")}
                    </p>
                    <Link
                        className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
                        to="/login"
                    >
                        {t("auth.callback.backToLogin")}
                    </Link>
                </div>
            ) : (
                <p className="text-neutral-500">{t("auth.callback.loading")}</p>
            )}
        </main>
    );
}
