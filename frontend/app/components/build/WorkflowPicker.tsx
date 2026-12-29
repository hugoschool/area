import { type ChangeEvent, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { listWorkflows } from "~/lib/api/workflows";
import type { WorkflowSummary } from "~/lib/workflow";

interface WorkflowPickerProps {
    currentId: number | null;
    dirty: boolean;
}

export default function WorkflowPicker({
    currentId,
    dirty,
}: WorkflowPickerProps) {
    const { t, i18n } = useTranslation();
    const navigate = useNavigate();
    const [workflows, setWorkflows] = useState<WorkflowSummary[]>([]);
    const [loaded, setLoaded] = useState(false);

    useEffect(() => {
        let cancelled = false;
        listWorkflows()
            .then((items) => {
                if (cancelled) return;
                setWorkflows(
                    [...items].sort((left, right) =>
                        right.updatedAt.localeCompare(left.updatedAt),
                    ),
                );
                setLoaded(true);
            })
            .catch(() => {
                if (!cancelled) setLoaded(true);
            });
        return () => {
            cancelled = true;
        };
    }, []);

    const dateFormat = new Intl.DateTimeFormat(i18n.language || "en", {
        dateStyle: "short",
        timeStyle: "short",
    });
    const empty = loaded && workflows.length === 0;

    function handleChange(event: ChangeEvent<HTMLSelectElement>) {
        const id = event.target.value;
        event.target.value = "";
        if (!id || id === String(currentId)) return;
        if (dirty && !window.confirm(t("build.resume.confirm"))) return;
        navigate(`/build?id=${id}`);
    }

    return (
        <>
            <label htmlFor="resume-workflow" className="sr-only">
                {t("build.resume.label")}
            </label>
            <select
                id="resume-workflow"
                value=""
                onChange={handleChange}
                disabled={empty}
                aria-label={t("build.resume.label")}
                className="max-w-full border border-neutral-300 bg-transparent px-2 py-1.5 disabled:opacity-40 dark:border-neutral-700 sm:max-w-56"
            >
                <option value="">
                    {empty
                        ? t("build.resume.empty")
                        : t("build.resume.placeholder")}
                </option>
                {workflows.map((workflow) => (
                    <option key={workflow.id} value={workflow.id}>
                        {workflow.name.trim() || t("build.untitled")} ·{" "}
                        {dateFormat.format(new Date(workflow.updatedAt))}
                    </option>
                ))}
            </select>
        </>
    );
}
