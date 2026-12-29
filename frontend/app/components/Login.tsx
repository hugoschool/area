import { type FormEvent, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { AuthError, loginRequest } from "~/lib/api/auth";
import ExternalAuthProviders from "./ExternalAuthProviders";

export default function Login() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [username, setUsername] = useState("");
    const [password, setPassword] = useState("");
    const [error, setError] = useState("");
    const [loading, setLoading] = useState(false);

    async function handleSubmit(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        setError("");
        setLoading(true);
        try {
            const { token } = await loginRequest(username, password);
            // shortcut: token kept in localStorage, move to a cookie if XSS becomes a concern
            localStorage.setItem("token", token);
            navigate("/profile", { replace: true });
        } catch (err) {
            setError(
                err instanceof AuthError && err.status === 401
                    ? t("login.invalid")
                    : t("login.error"),
            );
        } finally {
            setLoading(false);
        }
    }

    return (
        <div className="w-full max-w-sm flex flex-col gap-4">
            <form
                onSubmit={handleSubmit}
                className="w-full max-w-sm flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-6 shadow-sm dark:border-neutral-800 dark:bg-neutral-950 sm:p-8"
            >
                <h2 className="text-xl font-semibold">{t("login.title")}</h2>
                <label className="flex flex-col gap-1 text-sm">
                    {t("login.username")}
                    <input
                        name="username"
                        autoComplete="username"
                        required
                        value={username}
                        onChange={(e) => setUsername(e.target.value)}
                        className="rounded-lg border border-neutral-300 bg-transparent px-3 py-2 outline-none focus:border-neutral-900 dark:border-neutral-700 dark:focus:border-white"
                    />
                </label>
                <label className="flex flex-col gap-1 text-sm">
                    {t("login.password")}
                    <input
                        name="password"
                        type="password"
                        autoComplete="current-password"
                        required
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        className="rounded-lg border border-neutral-300 bg-transparent px-3 py-2 outline-none focus:border-neutral-900 dark:border-neutral-700 dark:focus:border-white"
                    />
                </label>
                {error && (
                    <p role="alert" className="text-sm text-red-600">
                        {error}
                    </p>
                )}
                <button
                    type="submit"
                    disabled={loading}
                    className="rounded-lg bg-neutral-900 py-2 font-medium text-white hover:bg-neutral-700 disabled:opacity-50 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200"
                >
                    {t("login.submit")}
                </button>
            </form>
            <ExternalAuthProviders />
        </div>
    );
}
