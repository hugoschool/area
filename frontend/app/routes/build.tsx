import { type ReactNode, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import CatalogPanel from "~/components/build/CatalogPanel";
import Inspector from "~/components/build/Inspector";
import { useWorkflowEditor } from "~/components/build/useWorkflowEditor";
import ValidationBar from "~/components/build/ValidationBar";
import WorkflowCanvas from "~/components/build/WorkflowCanvas";
import WorkflowPicker from "~/components/build/WorkflowPicker";
import { getWorkflow, saveWorkflow } from "~/lib/api/workflows";
import { type DraftWorkflow, workflowToDraft } from "~/lib/workflow";

export function meta() {
    return [{ title: "AREA · Build" }];
}

function emptyDraft(): DraftWorkflow {
    const now = new Date().toISOString();
    return {
        id: crypto.randomUUID(),
        name: "",
        enabled: true,
        actions: [],
        connections: [],
        createdAt: now,
        updatedAt: now,
    };
}

type SaveStatus = "saved" | "failed" | null;

export default function Build() {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const [searchParams] = useSearchParams();
    const id = searchParams.get("id");
    const token = useMemo(
        () =>
            typeof localStorage === "undefined"
                ? null
                : localStorage.getItem("token"),
        [],
    );

    const [initial, setInitial] = useState<DraftWorkflow | null>(null);
    const [loadFailed, setLoadFailed] = useState(false);
    const [catalogOpen, setCatalogOpen] = useState(true);
    const [status, setStatus] = useState<SaveStatus>(null);

    useEffect(() => {
        if (!token) return;
        setLoadFailed(false);
        setStatus(null);
        if (!id) {
            setInitial(emptyDraft());
            return;
        }
        let cancelled = false;
        getWorkflow(id)
            .then((workflow) => {
                if (!cancelled) setInitial(workflowToDraft(workflow));
            })
            .catch(() => {
                if (!cancelled) setLoadFailed(true);
            });
        return () => {
            cancelled = true;
        };
    }, [id, token]);

    function startNewWorkflow() {
        if (id) {
            navigate("/build");
            return;
        }
        setLoadFailed(false);
        setStatus(null);
        setInitial(emptyDraft());
    }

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

    if (!initial) {
        return (
            <div className="flex min-h-screen items-center justify-center">
                {t("build.loading")}
            </div>
        );
    }

    return (
        <BuildWorkspace
            key={initial.id}
            initial={initial}
            catalogOpen={catalogOpen}
            setCatalogOpen={setCatalogOpen}
            status={status}
            setStatus={setStatus}
            onNewWorkflow={startNewWorkflow}
        />
    );
}

interface BuildWorkspaceProps {
    initial: DraftWorkflow;
    catalogOpen: boolean;
    setCatalogOpen: (open: boolean) => void;
    status: SaveStatus;
    setStatus: (status: SaveStatus) => void;
    onNewWorkflow: () => void;
}

function BuildWorkspace({
    initial,
    catalogOpen,
    setCatalogOpen,
    status,
    setStatus,
    onNewWorkflow,
}: BuildWorkspaceProps): ReactNode {
    const { t } = useTranslation();
    const editor = useWorkflowEditor(initial);
    const [listVersion, setListVersion] = useState(0);

    async function handleSave() {
        if (editor.hasErrors) return;
        setStatus(null);
        try {
            const saved = await saveWorkflow(editor.toWorkflow());
            editor.markSaved(saved);
            setStatus("saved");
            setListVersion((version) => version + 1);
        } catch {
            setStatus("failed");
        }
    }

    function handleNewWorkflow() {
        if (editor.dirty && !window.confirm(t("build.resume.confirm"))) return;
        onNewWorkflow();
    }

    return (
        <div className="flex h-screen flex-col bg-white dark:bg-neutral-900">
            <header className="flex items-center gap-3 border-b border-neutral-300 px-3 py-2 text-sm dark:border-neutral-700">
                <Link
                    to="/"
                    className="text-neutral-500 hover:text-neutral-900 dark:hover:text-white"
                >
                    {t("build.back")}
                </Link>
                <input
                    type="text"
                    value={editor.draft.name}
                    onChange={(event) => editor.setName(event.target.value)}
                    placeholder={t("build.untitled")}
                    aria-label={t("build.inspector.name")}
                    className="flex-1 border border-neutral-300 bg-transparent px-2 py-1 dark:border-neutral-700"
                />
                {status === "saved" && (
                    <span className="text-neutral-500">{t("build.saved")}</span>
                )}
                {status === "failed" && (
                    <span className="text-red-600 dark:text-red-400">
                        {t("build.saveFailed")}
                    </span>
                )}
                <button
                    type="button"
                    onClick={handleNewWorkflow}
                    className="border border-neutral-300 px-2 py-1 dark:border-neutral-700"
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
                    className="border border-neutral-300 px-2 py-1 dark:border-neutral-700"
                >
                    {t("build.catalog.title")}
                </button>
                <button
                    type="button"
                    onClick={handleSave}
                    disabled={editor.hasErrors}
                    className="border border-neutral-300 px-2 py-1 disabled:opacity-40 dark:border-neutral-700"
                >
                    {t("build.save")}
                </button>
            </header>
            <div className="flex min-h-0 flex-1">
                {catalogOpen && (
                    <CatalogPanel
                        canAddTrigger={!editor.draft.trigger}
                        onAddTrigger={editor.addTrigger}
                        onAddAction={editor.addAction}
                        onClose={() => setCatalogOpen(false)}
                    />
                )}
                <main className="min-w-0 flex-1">
                    <WorkflowCanvas
                        nodes={editor.nodes}
                        edges={editor.edges}
                        onNodesChange={editor.onNodesChange}
                        onEdgesChange={editor.onEdgesChange}
                        onConnect={editor.onConnect}
                        onSelect={editor.select}
                        onAddTrigger={editor.addTrigger}
                        onAddAction={editor.addAction}
                    />
                </main>
                <Inspector
                    name={editor.draft.name}
                    enabled={editor.draft.enabled}
                    selected={editor.selected}
                    onNameChange={editor.setName}
                    onEnabledChange={editor.setEnabled}
                    onParamChange={(key, value) =>
                        editor.selected &&
                        editor.updateParam(editor.selected.id, key, value)
                    }
                    onRemove={() =>
                        editor.selected && editor.removeNode(editor.selected.id)
                    }
                />
            </div>
            <ValidationBar draft={editor.draft} issues={editor.issues} />
        </div>
    );
}
