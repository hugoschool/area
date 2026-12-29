import {
    type ReactNode,
    useCallback,
    useEffect,
    useMemo,
    useState,
} from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import CatalogPanel from "~/components/build/CatalogPanel";
import Inspector from "~/components/build/Inspector";
import RunsPanel from "~/components/build/RunsPanel";
import { useWorkflowEditor } from "~/components/build/useWorkflowEditor";
import ValidationBar from "~/components/build/ValidationBar";
import WorkflowCanvas from "~/components/build/WorkflowCanvas";
import WorkflowPicker from "~/components/build/WorkflowPicker";
import { getCatalog } from "~/lib/api/catalog";
import { ApiError } from "~/lib/api/request";
import {
    createWorkflow,
    getWorkflow,
    updateWorkflow,
} from "~/lib/api/workflows";
import {
    buildCatalogIndex,
    type CatalogIndex,
    findCapability,
} from "~/lib/catalog";
import {
    type DraftWorkflow,
    emptyDraft,
    viewToDraft,
    type WorkflowView,
} from "~/lib/workflow";

export function meta() {
    return [{ title: "AREA · Build" }];
}

type SaveStatus = "saved" | "failed" | null;

export default function Build() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const location = useLocation();
    const [searchParams] = useSearchParams();
    const idParam = searchParams.get("id");
    const token = useMemo(
        () =>
            typeof localStorage === "undefined"
                ? null
                : localStorage.getItem("token"),
        [],
    );

    const [catalog, setCatalog] = useState<CatalogIndex | null>(null);
    const [catalogFailed, setCatalogFailed] = useState(false);
    const [catalogRetry, setCatalogRetry] = useState(0);
    const [initial, setInitial] = useState<DraftWorkflow | null>(null);
    const [loadFailed, setLoadFailed] = useState(false);
    const [catalogOpen, setCatalogOpen] = useState(
        () => typeof window === "undefined" || window.innerWidth >= 1024,
    );
    const [status, setStatus] = useState<SaveStatus>(null);
    const [webhookUrl, setWebhookUrl] = useState<string | null>(null);
    const [workspaceKey, setWorkspaceKey] = useState(0);

    const handleUnauthorized = useCallback(() => {
        if (typeof localStorage !== "undefined") {
            localStorage.removeItem("token");
        }
        navigate("/login", { replace: true });
    }, [navigate]);

    useEffect(() => {
        if (!token) return;
        let cancelled = false;
        setCatalogFailed(false);
        getCatalog(catalogRetry > 0)
            .then((catalogData) => {
                if (!cancelled) {
                    setCatalog(buildCatalogIndex(catalogData));
                }
            })
            .catch(() => {
                if (!cancelled) setCatalogFailed(true);
            });
        return () => {
            cancelled = true;
        };
    }, [token, catalogRetry]);

    useEffect(() => {
        if (!token) return;
        if (!idParam) {
            setLoadFailed(false);
            setStatus(null);
            setWebhookUrl(null);
            setInitial(emptyDraft());
            return;
        }

        const id = Number(idParam);
        if (!Number.isInteger(id) || id <= 0) {
            setLoadFailed(true);
            return;
        }

        const saved = Boolean(
            (location.state as { saved?: boolean } | null)?.saved,
        );
        setLoadFailed(false);
        setStatus(saved ? "saved" : null);
        setWebhookUrl(null);

        let cancelled = false;
        getWorkflow(id)
            .then((view) => {
                if (cancelled) return;
                setInitial(viewToDraft(view));
                setWebhookUrl(view.webhookUrl ?? null);
            })
            .catch((error) => {
                if (cancelled) return;
                if (error instanceof ApiError && error.status === 401) {
                    handleUnauthorized();
                    return;
                }
                setLoadFailed(true);
            });
        return () => {
            cancelled = true;
        };
    }, [idParam, token, handleUnauthorized, location.state]);

    const startNewWorkflow = useCallback(() => {
        setLoadFailed(false);
        setStatus(null);
        setWebhookUrl(null);
        setInitial(emptyDraft());
        setWorkspaceKey((key) => key + 1);
        if (idParam) {
            navigate("/build", { replace: true, state: null });
        }
    }, [idParam, navigate]);

    const handleSaved = useCallback(
        (view: WorkflowView) => {
            setInitial(viewToDraft(view));
            setWebhookUrl(view.webhookUrl ?? null);
            setStatus("saved");
            if (idParam !== String(view.id)) {
                navigate(`/build?id=${view.id}`, {
                    replace: true,
                    state: { saved: true },
                });
            }
        },
        [idParam, navigate],
    );

    if (!token) {
        return (
            <div className="flex min-h-screen flex-col items-center justify-center gap-4 p-4">
                <p>{t("build.authRequired")}</p>
                <Link to="/login" className="underline">
                    {t("build.signIn")}
                </Link>
            </div>
        );
    }

    if (catalogFailed && !catalog) {
        return (
            <div className="flex min-h-screen flex-col items-center justify-center gap-4 p-4">
                <p>{t("build.catalog.error")}</p>
                <button
                    type="button"
                    onClick={() => setCatalogRetry((value) => value + 1)}
                    className="border border-neutral-300 px-3 py-1 dark:border-neutral-700"
                >
                    {t("build.catalog.retry")}
                </button>
            </div>
        );
    }

    if (loadFailed) {
        return (
            <div className="flex min-h-screen flex-col items-center justify-center gap-4 p-4">
                <p>{t("build.notFound")}</p>
                <Link to="/build" className="underline">
                    {t("build.startNew")}
                </Link>
            </div>
        );
    }

    if (!catalog || !initial) {
        return (
            <div className="flex min-h-screen flex-col items-center justify-center gap-2">
                <span>{t("build.loading")}</span>
                {!catalog && !catalogFailed && (
                    <span className="text-xs text-neutral-500">
                        {t("build.catalog.loading")}
                    </span>
                )}
            </div>
        );
    }

    return (
        <BuildWorkspace
            key={`${initial.id ?? "new"}:${workspaceKey}`}
            initial={initial}
            index={catalog}
            catalogOpen={catalogOpen}
            setCatalogOpen={setCatalogOpen}
            status={status}
            setStatus={setStatus}
            webhookUrl={webhookUrl}
            onNewWorkflow={startNewWorkflow}
            onSaved={handleSaved}
            onUnauthorized={handleUnauthorized}
        />
    );
}

interface BuildWorkspaceProps {
    initial: DraftWorkflow;
    index: CatalogIndex;
    catalogOpen: boolean;
    setCatalogOpen: (open: boolean) => void;
    status: SaveStatus;
    setStatus: (status: SaveStatus) => void;
    webhookUrl: string | null;
    onNewWorkflow: () => void;
    onSaved: (view: WorkflowView) => void;
    onUnauthorized: () => void;
}

function BuildWorkspace({
    initial,
    index,
    catalogOpen,
    setCatalogOpen,
    status,
    setStatus,
    webhookUrl,
    onNewWorkflow,
    onSaved,
    onUnauthorized,
}: BuildWorkspaceProps): ReactNode {
    const { t } = useTranslation();
    const editor = useWorkflowEditor(initial, index);
    const [listVersion, setListVersion] = useState(0);
    const [saving, setSaving] = useState(false);

    useEffect(() => {
        if (editor.dirty) setStatus(null);
    }, [editor.dirty, setStatus]);

    async function handleSave() {
        if (editor.hasErrors || saving) return;
        setStatus(null);
        setSaving(true);
        try {
            const input = editor.toInput();
            const view =
                editor.draft.id === null
                    ? await createWorkflow(input)
                    : await updateWorkflow(editor.draft.id, input);
            editor.markSaved(view);
            onSaved(view);
            setListVersion((version) => version + 1);
        } catch (error) {
            if (error instanceof ApiError && error.status === 401) {
                onUnauthorized();
                return;
            }
            if (error instanceof ApiError && error.details.length > 0) {
                editor.setServerDetails(error.details);
            }
            setStatus("failed");
        } finally {
            setSaving(false);
        }
    }

    function handleNewWorkflow() {
        if (editor.dirty && !window.confirm(t("build.resume.confirm"))) return;
        onNewWorkflow();
    }

    const trigger = editor.draft.nodes.find(
        (node) => node.kind === "action" && node.ref === "trigger",
    );
    const triggerCapability = trigger
        ? findCapability(index, trigger.kind, trigger.service, trigger.name)
        : undefined;
    const hasWebhookTrigger =
        triggerCapability?.trigger === "webhook" &&
        trigger?.service === "webhook";

    return (
        <div className="flex min-h-dvh flex-col bg-white dark:bg-neutral-900 lg:h-screen lg:overflow-hidden">
            <header className="flex flex-wrap items-center gap-2 border-b border-neutral-300 px-3 py-2 text-sm dark:border-neutral-700">
                <Link
                    to="/"
                    className="py-1 text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("build.back")}
                </Link>
                <input
                    type="text"
                    value={editor.draft.name}
                    onChange={(event) => editor.setName(event.target.value)}
                    placeholder={t("build.untitled")}
                    aria-label={t("build.inspector.name")}
                    className="min-w-0 flex-1 basis-40 rounded-md border border-neutral-300 bg-transparent px-2 py-1.5 dark:border-neutral-700"
                />
                <div className="flex flex-wrap items-center gap-2">
                    {status === "saved" && (
                        <span role="status" className="text-neutral-500">
                            {t("build.saved")}
                        </span>
                    )}
                    {status === "failed" && (
                        <span
                            role="alert"
                            className="text-red-600 dark:text-red-400"
                        >
                            {t("build.saveFailed")}
                        </span>
                    )}
                    <button
                        type="button"
                        onClick={handleNewWorkflow}
                        className="rounded-md border border-neutral-300 px-2.5 py-1.5 dark:border-neutral-700"
                    >
                        {t("build.newWorkflow")}
                    </button>
                    <WorkflowPicker
                        key={listVersion}
                        currentId={editor.draft.id}
                        dirty={editor.dirty}
                    />
                    <button
                        type="button"
                        onClick={() => setCatalogOpen(!catalogOpen)}
                        aria-expanded={catalogOpen}
                        aria-controls="editor-catalog"
                        className="rounded-md border border-neutral-300 px-2.5 py-1.5 dark:border-neutral-700"
                    >
                        {t("build.catalog.title")}
                    </button>
                    <button
                        type="button"
                        onClick={() => void handleSave()}
                        disabled={editor.hasErrors || saving}
                        className="rounded-md border border-neutral-300 px-2.5 py-1.5 font-medium disabled:opacity-40 dark:border-neutral-700"
                    >
                        {t("build.save")}
                    </button>
                </div>
            </header>
            <div className="flex min-h-0 flex-1 flex-col lg:flex-row">
                {catalogOpen && (
                    <CatalogPanel
                        index={index}
                        canAddTrigger={editor.canAddTrigger}
                        canAddCondition={editor.canAddCondition}
                        onAdd={editor.addNode}
                        onClose={() => setCatalogOpen(false)}
                    />
                )}
                <main className="h-[55vh] min-h-72 min-w-0 flex-1 lg:h-auto lg:min-h-0">
                    <WorkflowCanvas
                        nodes={editor.nodes}
                        edges={editor.edges}
                        onNodesChange={editor.onNodesChange}
                        onEdgesChange={editor.onEdgesChange}
                        onConnect={editor.onConnect}
                        onReconnect={editor.onReconnect}
                        onSelect={editor.select}
                        onAddNode={editor.addNode}
                    />
                </main>
                <aside className="flex w-full shrink-0 flex-col border-t border-neutral-300 dark:border-neutral-700 lg:h-full lg:w-80 lg:border-l lg:border-t-0">
                    <div className="min-h-0 flex-1 overflow-y-auto">
                        <Inspector
                            name={editor.draft.name}
                            enabled={editor.draft.enabled}
                            selected={editor.selected}
                            onNameChange={editor.setName}
                            onEnabledChange={editor.setEnabled}
                            onParamChange={(key, value) =>
                                editor.selected &&
                                editor.updateParam(
                                    editor.selected.id,
                                    key,
                                    value,
                                )
                            }
                            onRemove={() =>
                                editor.selected &&
                                editor.removeNode(editor.selected.id)
                            }
                        />
                    </div>
                    <RunsPanel
                        workflowId={editor.draft.id}
                        webhookUrl={webhookUrl}
                        enabled={editor.draft.enabled}
                        hasWebhookTrigger={hasWebhookTrigger}
                        onUnauthorized={onUnauthorized}
                    />
                </aside>
            </div>
            <ValidationBar
                draft={editor.draft}
                issues={editor.issues}
                serverDetails={editor.serverDetails}
                connectionMessage={editor.connectionMessage}
            />
        </div>
    );
}
