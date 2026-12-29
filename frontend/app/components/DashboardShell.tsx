import { type KeyboardEvent, type ReactNode, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";

export type DashboardTab = "account" | "workflows";

const tabs: { id: DashboardTab; labelKey: string; path: string }[] = [
    { id: "account", labelKey: "dashboard.account", path: "/profile" },
    {
        id: "workflows",
        labelKey: "dashboard.workflows",
        path: "/profile/workflow",
    },
];

interface DashboardShellProps {
    activeTab: DashboardTab;
    children: ReactNode;
}

export default function DashboardShell({
    activeTab,
    children,
}: DashboardShellProps) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const tabRefs = useRef<Record<DashboardTab, HTMLButtonElement | null>>({
        account: null,
        workflows: null,
    });

    function selectTab(tab: (typeof tabs)[number]) {
        navigate(tab.path);
    }

    function handleKeyDown(
        event: KeyboardEvent<HTMLButtonElement>,
        index: number,
    ) {
        let nextIndex: number | null = null;
        if (event.key === "ArrowRight") {
            nextIndex = (index + 1) % tabs.length;
        } else if (event.key === "ArrowLeft") {
            nextIndex = (index - 1 + tabs.length) % tabs.length;
        } else if (event.key === "Home") {
            nextIndex = 0;
        } else if (event.key === "End") {
            nextIndex = tabs.length - 1;
        }
        if (nextIndex === null) {
            return;
        }
        event.preventDefault();
        const next = tabs[nextIndex];
        selectTab(next);
        window.setTimeout(() => tabRefs.current[next.id]?.focus(), 0);
    }

    return (
        <div className="flex min-h-dvh flex-col bg-neutral-50 text-neutral-950 dark:bg-neutral-900 dark:text-neutral-50">
            <a
                href="#main-content"
                className="sr-only focus:not-sr-only focus:absolute focus:left-4 focus:top-4 focus:z-50 focus:rounded-lg focus:bg-white focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-neutral-900 focus:shadow-lg dark:focus:bg-neutral-950 dark:focus:text-white"
            >
                {t("dashboard.skipToContent")}
            </a>
            <header className="border-b border-neutral-200 bg-white dark:border-neutral-800 dark:bg-neutral-950">
                <div className="mx-auto flex w-full max-w-4xl flex-col gap-3 px-4 py-4 sm:flex-row sm:items-center sm:justify-between sm:px-6">
                    <div className="flex items-baseline gap-2">
                        <h1 className="text-lg font-semibold tracking-tight">
                            AREA
                        </h1>
                        <span className="text-sm text-neutral-500">
                            {t("dashboard.title")}
                        </span>
                    </div>
                    <div
                        role="tablist"
                        aria-label={t("dashboard.tabsLabel")}
                        className="flex w-full gap-1 rounded-lg bg-neutral-100 p-1 dark:bg-neutral-900 sm:w-auto"
                    >
                        {tabs.map((tab, index) => {
                            const selected = tab.id === activeTab;
                            return (
                                <button
                                    key={tab.id}
                                    ref={(node) => {
                                        tabRefs.current[tab.id] = node;
                                    }}
                                    id={`dashboard-tab-${tab.id}`}
                                    type="button"
                                    role="tab"
                                    aria-selected={selected}
                                    aria-controls="dashboard-panel"
                                    tabIndex={selected ? 0 : -1}
                                    onClick={() => selectTab(tab)}
                                    onKeyDown={(event) =>
                                        handleKeyDown(event, index)
                                    }
                                    className={`flex-1 whitespace-nowrap rounded-md px-3 py-1.5 text-sm font-medium transition-colors sm:flex-none ${
                                        selected
                                            ? "bg-white text-neutral-950 shadow-sm dark:bg-neutral-800 dark:text-white"
                                            : "text-neutral-600 hover:text-neutral-950 dark:text-neutral-400 dark:hover:text-white"
                                    }`}
                                >
                                    {t(tab.labelKey)}
                                </button>
                            );
                        })}
                    </div>
                </div>
            </header>
            <main
                id="main-content"
                className="mx-auto flex w-full max-w-4xl flex-1 flex-col gap-6 px-4 py-6 sm:px-6 sm:py-8"
            >
                <div
                    id="dashboard-panel"
                    role="tabpanel"
                    aria-labelledby={`dashboard-tab-${activeTab}`}
                    className="flex flex-col gap-6"
                >
                    {children}
                </div>
            </main>
        </div>
    );
}
