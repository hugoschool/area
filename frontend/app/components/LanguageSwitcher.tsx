import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

const languages = [
    { code: "en", label: "English" },
    { code: "fr", label: "Français" },
] as const;

type LanguageCode = (typeof languages)[number]["code"];

const copy = {
    en: {
        title: "Language",
        description: "Choose the language of the interface.",
        error: "Could not change the language, try again.",
    },
    fr: {
        title: "Langue",
        description: "Choisissez la langue de l'interface.",
        error: "Impossible de changer de langue, réessayez.",
    },
} as const;

const cardClass =
    "w-full max-w-sm flex flex-col gap-4 rounded-2xl border border-neutral-200 bg-white p-8 shadow-sm dark:border-neutral-800 dark:bg-neutral-950";

const selectClass =
    "rounded-lg border border-neutral-300 bg-transparent px-3 py-2 outline-none focus:border-neutral-900 disabled:opacity-50 dark:border-neutral-700 dark:focus:border-white";

function normalizeLanguage(language: string | undefined): LanguageCode {
    return language?.toLowerCase().startsWith("fr") ? "fr" : "en";
}

export default function LanguageSwitcher() {
    const { i18n } = useTranslation();
    const language = normalizeLanguage(i18n.resolvedLanguage ?? i18n.language);
    const [changing, setChanging] = useState(false);
    const [error, setError] = useState(false);

    useEffect(() => {
        document.documentElement.lang = language;
    }, [language]);

    async function handleChange(next: string) {
        if (next === language) {
            return;
        }

        setChanging(true);
        setError(false);
        try {
            await i18n.changeLanguage(next);
        } catch {
            setError(true);
        } finally {
            setChanging(false);
        }
    }

    const text = copy[language];

    return (
        <section className={cardClass}>
            <div className="flex flex-col gap-1">
                <h2 id="language-title" className="text-xl font-semibold">
                    {text.title}
                </h2>
                <p
                    id="language-description"
                    className="text-sm text-neutral-500"
                >
                    {text.description}
                </p>
            </div>
            <select
                aria-labelledby="language-title"
                aria-describedby="language-description"
                value={language}
                disabled={changing}
                onChange={(event) => {
                    void handleChange(event.target.value);
                }}
                className={selectClass}
            >
                {languages.map(({ code, label }) => (
                    <option key={code} value={code}>
                        {label}
                    </option>
                ))}
            </select>
            {error && (
                <p role="alert" className="text-sm text-red-600">
                    {text.error}
                </p>
            )}
        </section>
    );
}
