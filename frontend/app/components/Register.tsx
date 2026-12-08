import { type FormEvent, useState } from "react";
import { useTranslation } from "react-i18next";

const API_URL = import.meta.env.VITE_API_URL ?? "http://localhost:8080";

export default function Register() {
    const { t } = useTranslation();
    const [username, setUsername] = useState("");
    const [password, setPassword] = useState("");
    const [confirm, setConfirm] = useState("");
    const [error, setError] = useState("");
    const [loading, setLoading] = useState(false);

    async function handleSubmit(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        setError("");
        if (password !== confirm) {
            setError(t("register.mismatch"));
            return;
        }
        setLoading(true);
        try {
            const res = await fetch(`${API_URL}/register`, {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ username, password }),
            });
            if (!res.ok) {
                setError(
                    res.status === 409
                        ? t("register.taken")
                        : t("register.error"),
                );
                return;
            }
            const { token } = (await res.json()) as { token: string };
            // shortcut: token kept in localStorage, move to a cookie if XSS becomes a concern
            localStorage.setItem("token", token);
        } catch {
            setError(t("register.error"));
        } finally {
            setLoading(false);
        }
    }

    return (
        <form
            onSubmit={handleSubmit}
            className="w-full max-w-sm flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950"
        >
            <h2 className="text-xl font-semibold">{t("register.title")}</h2>
            <label className="flex flex-col gap-1 text-sm">
                {t("register.username")}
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
                {t("register.password")}
                <input
                    name="password"
                    type="password"
                    autoComplete="new-password"
                    required
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    className="rounded-lg border border-neutral-300 bg-transparent px-3 py-2 outline-none focus:border-neutral-900 dark:border-neutral-700 dark:focus:border-white"
                />
            </label>
            <label className="flex flex-col gap-1 text-sm">
                {t("register.confirm")}
                <input
                    name="confirm"
                    type="password"
                    autoComplete="new-password"
                    required
                    value={confirm}
                    onChange={(e) => setConfirm(e.target.value)}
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
                {t("register.submit")}
            </button>
        </form>
    );
}
