import { useTranslation } from "react-i18next";
import { Link } from "react-router";

export function meta() {
    return [
        { title: "AREA" },
        { name: "description", content: "Welcome to the AREA project" },
    ];
}

export default function Home() {
    const { t } = useTranslation();

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            <div className="flex flex-row gap-7">
                <Link to="/register">Register</Link>
                <Link to="/login">Login</Link>
            </div>
        </main>
    );
}
