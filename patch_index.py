import json
from pathlib import Path

path = Path("frontend/assets/i18n.json")
data = json.loads(path.read_text(encoding="utf-8"))

updates = {
    "pl": {
        "snapshotDesc": "Migawki tylko dla pakietów krytycznych (np. jądro, sterowniki GPU, systemd, glibc; retencja:",
        "criticalPkgBadge": "Krytyczny",
        "criticalPkgTooltip": "Pakiet krytyczny — przed aktualizacją zostanie wykonana migawka",
    },
    "en": {
        "snapshotDesc": "Snapshots only for critical packages (e.g. kernel, GPU drivers, systemd, glibc; keep:",
        "criticalPkgBadge": "Critical",
        "criticalPkgTooltip": "Critical package — a snapshot will be created before updating",
    },
    "de": {
        "snapshotDesc": "Snapshots nur für kritische Pakete (z. B. Kernel, GPU-Treiber, systemd, glibc; behalten:",
        "criticalPkgBadge": "Kritisch",
        "criticalPkgTooltip": "Kritisches Paket — vor dem Update wird ein Snapshot erstellt",
    },
    "es": {
        "snapshotDesc": "Instantáneas solo para paquetes críticos (p. ej. kernel, controladores GPU, systemd, glibc; conservar:",
        "criticalPkgBadge": "Crítico",
        "criticalPkgTooltip": "Paquete crítico — se creará una instantánea antes de actualizar",
    },
    "fr": {
        "snapshotDesc": "Instantanés uniquement pour les paquets critiques (ex. noyau, pilotes GPU, systemd, glibc ; garder :",
        "criticalPkgBadge": "Critique",
        "criticalPkgTooltip": "Paquet critique — un instantané sera créé avant la mise à jour",
    },
    "it": {
        "snapshotDesc": "Snapshot solo per i pacchetti critici (es. kernel, driver GPU, systemd, glibc; conserva:",
        "criticalPkgBadge": "Critico",
        "criticalPkgTooltip": "Pacchetto critico — verrà creata un'istantanea prima dell'aggiornamento",
    },
}

for lang, entries in updates.items():
    if lang in data and isinstance(data[lang], dict):
        data[lang].update(entries)

path.write_text(
    json.dumps(data, ensure_ascii=False, indent=2) + "\n",
    encoding="utf-8",
)
print("Zaktualizowano opisy migawek i klucze tłumaczeń w frontend/assets/i18n.json")
