import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
    type AuthProvider,
    authLoginUrl,
    getAuthProviders,
} from "~/lib/api/auth";

export default function ExternalAuthProviders() {
    const { t } = useTranslation();
    const [providers, setProviders] = useState<AuthProvider[]>([]);

    useEffect(() => {
        let cancelled = false;
        getAuthProviders()
            .then((items) => {
                if (!cancelled) {
                    setProviders(items);
                }
            })
            .catch(() => {
                if (!cancelled) {
                    setProviders([]);
                }
            });
        return () => {
            cancelled = true;
        };
    }, []);

    if (providers.length === 0) {
        return null;
    }

    return (
        <div className="flex flex-col gap-3">
            <p className="text-center text-xs uppercase tracking-wide text-neutral-500">
                {t("auth.or")}
            </p>
            {providers.map((provider) => (
                <a
                    key={provider.id}
                    href={authLoginUrl(provider.id)}
                    className="inline-flex min-h-11 items-center justify-center rounded-lg border border-neutral-300 px-3 py-2 text-center text-sm font-medium hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-900"
                >
                    {t("auth.continueWith", { provider: provider.name })}
                </a>
            ))}
        </div>
    );
}
