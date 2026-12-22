import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import en from "../../public/locales/en/translation.json";
import fr from "../../public/locales/fr/translation.json";

void i18n.use(initReactI18next).init({
    lng: "en",
    fallbackLng: "en",
    resources: {
        en: {
            translation: en,
        },
        fr: {
            translation: fr,
        },
    },
    interpolation: {
        escapeValue: false,
    },
    initAsync: false,
});

export default i18n;
