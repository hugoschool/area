import { type FormEvent, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import {
    getApiUrl,
    getDefaultApiUrl,
    resetApiUrl,
    setApiUrl,
} from "~/lib/api/common";

const inputClass =
    "rounded-lg border border-neutral-300 bg-transparent px-3 py-2 outline-none focus:border-neutral-900 dark:border-neutral-700 dark:focus:border-white";

const primaryButtonClass =
    "rounded-lg bg-neutral-900 py-2 font-medium text-white hover:bg-neutral-700 disabled:opacity-50 dark:bg-white dark:text-neutral-900 dark:hover:bg-neutral-200";

const secondaryButtonClass =
    "rounded-lg border border-neutral-300 py-2 font-medium hover:border-neutral-900 disabled:opacity-50 dark:border-neutral-700 dark:hover:border-white";

export default function BackendSettings() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [url, setUrl] = useState(getApiUrl);
    const [error, setError] = useState(false);
    const [saved, setSaved] = useState(false);

    function signOutIfUrlChanged(previous: string, next: string) {
        if (previous === next || localStorage.getItem("token") === null) {
            return;
        }

        localStorage.removeItem("token");
        navigate("/login", { replace: true });
    }

    function handleSubmit(e: FormEvent<HTMLFormElement>) {
        e.preventDefault();
        const previous = getApiUrl();
        try {
            const normalized = setApiUrl(url);
            setUrl(normalized);
            setError(false);
            setSaved(true);
            signOutIfUrlChanged(previous, normalized);
        } catch {
            setError(true);
            setSaved(false);
        }
    }

    function handleReset() {
        const previous = getApiUrl();
        resetApiUrl();
        const next = getApiUrl();
        setUrl(next);
        setError(false);
        setSaved(true);
        signOutIfUrlChanged(previous, next);
    }

    return (
        <form
            onSubmit={handleSubmit}
            className="w-full max-w-sm flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950"
        >
            <div className="flex flex-col gap-1">
                <h2 className="text-xl font-semibold">{t("settings.title")}</h2>
                <p className="text-sm text-neutral-500">
                    {t("settings.description")}
                </p>
            </div>
            <label className="flex flex-col gap-1 text-sm">
                {t("settings.backendUrl")}
                <input
                    name="backendUrl"
                    type="text"
                    inputMode="url"
                    autoComplete="url"
                    autoCapitalize="none"
                    spellCheck={false}
                    value={url}
                    onChange={(e) => {
                        setUrl(e.target.value);
                        setError(false);
                        setSaved(false);
                    }}
                    className={inputClass}
                />
            </label>
            <p className="text-xs text-neutral-500">
                {t("settings.defaultHint", { url: getDefaultApiUrl() })}
            </p>
            {error && (
                <p role="alert" className="text-sm text-red-600">
                    {t("settings.invalid")}
                </p>
            )}
            {saved && !error && (
                <p role="status" className="text-sm text-green-600">
                    {t("settings.saved")}
                </p>
            )}
            <button type="submit" className={primaryButtonClass}>
                {t("settings.save")}
            </button>
            <button
                type="button"
                onClick={handleReset}
                className={secondaryButtonClass}
            >
                {t("settings.reset")}
            </button>
        </form>
    );
}
