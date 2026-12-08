import { useState } from "react";
import { useTranslation } from "react-i18next";
import Login from "../components/Login";
import Register from "../components/Register";

export function meta() {
    return [
        { title: "AREA" },
        { name: "description", content: "Welcome to the AREA project" },
    ];
}

export default function Home() {
    const { t } = useTranslation();
    const [registering, setRegistering] = useState(false);

    return (
        <main className="min-h-screen flex flex-col items-center justify-center gap-8 p-4">
            <div className="text-center">
                <h1 className="font-bold text-6xl">AREA</h1>
                <h2 className="text-neutral-500">{t("description")}</h2>
            </div>
            {registering ? <Register /> : <Login />}
            <button
                type="button"
                onClick={() => setRegistering(!registering)}
                className="text-sm text-neutral-500 underline hover:text-neutral-900 dark:hover:text-white"
            >
                {registering ? t("register.switch") : t("login.switch")}
            </button>
        </main>
    );
}
