import { useTranslation } from "react-i18next";

export function meta() {
    return [
        { title: "AREA" },
        { name: "description", content: "Welcome to the AREA project" },
    ];
}

export default function Home() {
    const { t } = useTranslation();

    return (
        <>
            <h1 className="font-bold text-6xl">AREA</h1>
            <h2>{t("description")}</h2>
        </>
    );
}
