# remoteMe

**Webseite:** https://fmatsch.ist/remoteMe/ · **Entwicklung/Mac-Setup:** [DEVELOPMENT.md](DEVELOPMENT.md)

Selbst gehostetes Fernwartungs-Tool für Windows, Linux und macOS. Der Zugriff läuft im Browser: Bildschirm sehen, Maus und Tastatur bedienen, Dateien per Drag & Drop in beide Richtungen schieben, Zwischenablage teilen.

```
 Browser (Viewer)  <──HTTPS/WSS──>  Relay-Server  <──WSS──  Agent (Zielrechner)
```

Beide Seiten verbinden sich **ausgehend** zum Server – am Zielrechner sind keine Portfreigaben nötig.

## So funktioniert die Einrichtung

1. **Server:** im Browser öffnen und einen **Benutzer anlegen**.
2. **Zielrechner:** remoteMe starten, Server eintragen und ein **Zugriffspasswort** festlegen (mindestens 6 Zeichen). Angezeigt wird ein 6-stelliger **Code**.
3. **Am steuernden Rechner** (Mac-App „Computer fernsteuern“ oder Weboberfläche): der Zielrechner erscheint als **verfügbar**. Mit Code **und** Zugriffspasswort übernehmen. Danach reicht ein Klick auf „Verbinden“.

Beim ersten Start fragt die Mac-App, ob der Computer **nur als Ziel** dienen oder als **Vollversion** auch andere fernsteuern soll (später änderbar).

## Server

```powershell
.\remoteme-server-windows-amd64.exe -addr :8080 -data remoteme-data.json
```

| Option | Bedeutung |
|---|---|
| `-addr` | Adresse/Port (Standard `:8080`) |
| `-data` | Datei für Benutzer und Geräte (Passwörter als bcrypt-Hash) |
| `-cert`, `-key` | TLS-Zertifikat direkt im Server; alternativ Reverse-Proxy (Caddy, nginx) davor |
| `-open-registration` | Registrierung für alle erlauben. Ohne die Option kann **nur der erste Benutzer** sich registrieren, weitere mit `server adduser <name> <passwort>` |

**Im Internet nur mit TLS betreiben** (Passwort, Sitzungs-Cookie und Bildschirminhalt laufen sonst im Klartext). Beispiel Caddy: `remoteme.example.com { reverse_proxy localhost:8080 }` – WebSockets funktionieren automatisch; `X-Forwarded-For` wird für das Login-Limit ausgewertet.

**Benutzer verwalten** (Deployment mit `deploy/deploy.sh`):

```bash
deploy/user.sh                  # anlegen oder Passwort ändern (verdeckte Abfrage)
deploy/user.sh --totp NAME      # Authenticator-App als zweiten Faktor einrichten (empfohlen)
deploy/user.sh --totp-off NAME  # zweiten Faktor abschalten (z. B. Telefon verloren)
deploy/user.sh --delete NAME    # Benutzer samt seinen Computern löschen
```

## Auslastung und Updates

* **Monitor:** Die Geräteliste (Browser; Mac-App: Knopf „Monitor“) zeigt für jeden verbundenen eigenen Computer CPU, RAM, Festplatten und Netzwerk mit Verlauf der letzten 10 Minuten.
* **Updates ohne Neuinstallation (ab 1.5.0):** Ist auf dem Server eine neuere Version bereitgestellt (`deploy/publish-update.sh`), erscheint beim Computer „Auf X aktualisieren“. Kopplung, Dienst und – auf dem Mac – die Freigaben bleiben erhalten. Pakete sind signiert; nur neuere Versionen werden angenommen. Computer mit 1.4.0 oder älter einmal von Hand auf 1.5.0 bringen.

## Agent

* **Windows:** `remoteme-agent-windows-amd64.exe` doppelklicken. Läuft ohne Fenster im Hintergrund; Einstellungen unter `http://127.0.0.1:17321` (erneutes Starten öffnet die Seite wieder).
* **Windows, auch gesperrt oder abgemeldet:** nach dem Verbinden auf der Einrichtungsseite **„Als Dienst installieren“** (Administratorrechte). Der Dienst läuft mit Systemrechten und erlaubt Zugriff auf Sperr- und Anmeldebildschirm; in der Sitzung gibt es dafür den Knopf **Strg+Alt+Entf**. Aktualisieren oder entfernen: die (neue) `remoteMe.exe` starten und die Frage beantworten. Wer sich an deinem remoteMe-Konto anmelden kann, hat auf solchen Rechnern volle Rechte – zweiten Faktor einschalten.
* **ffmpeg** liegt dem Windows-Download bei (GPL, siehe `ffmpeg-LICENSE.txt`) und sorgt für H.264, auch ohne Grafikkarte.
* **Linux:** Programm für `amd64`/`arm64`. Unterstützt **Wayland mit wlroots** (labwc auf Raspberry Pi OS, sway) und **X11**; GNOME/KDE unter Wayland nicht. Zwischenablage braucht `wl-clipboard`, `xclip` oder `xsel`; H.264 braucht `ffmpeg`.
* **HackberryPi / Raspberry Pi:** `deploy/install-hackberry.sh [ssh-host]` installiert nach `~/.local/share/remoteme` mit zwei Desktop-Symbolen: **remoteMe** (diesen Rechner freigeben) und **remoteMe Steuern** (andere Computer fernsteuern). Keine Administratorrechte nötig; spätere Updates gehen aus der Geräteliste.
* **macOS (13+):** `./build-macos.sh --dmg` baut `remoteMe.app` (Menüleistensymbol, Apple Silicon + Intel). Beim ersten Start fragt macOS nach **Bildschirmaufnahme** und **Bedienungshilfen** (*Systemeinstellungen → Datenschutz & Sicherheit*); danach die App einmal neu starten. Die Einrichtung erfolgt in einem **nativen Fenster** (kein Browser nötig); es öffnet sich beim ersten Start und danach über das Menüleistensymbol → „Einstellungen …“.

Server-Adresse vorbelegen: `.\build.ps1 -Server https://remoteme.example.com` – dann muss am Zielrechner nur noch der Benutzername eingetragen werden.

Logs: `agent.log` im Konfigurationsordner (`%APPDATA%\remoteMe`, `~/.config/remoteMe`, `~/Library/Application Support/remoteMe`).

## Bedienung im Browser

* **Maus/Tastatur** direkt im Bild; **Vollbild** fängt auch Tastenkombinationen ab (Chrome/Edge).
* **Dateien hochladen:** Dateien aus dem Explorer auf das Fenster ziehen → landen im im Dateipanel geöffneten Ordner (Standard: Desktop).
* **Dateien herunterladen:** im Dateipanel Datei doppelklicken oder per Drag & Drop auf den lokalen Desktop/Explorer ziehen (Chrome/Edge; Ordner kommen als ZIP).
* **Zwischenablage:** Text wird bei Strg+V zum Zielrechner gesendet und Änderungen am Zielrechner werden übernommen.
* Mehrere Bildschirme: Auswahl in der Leiste. Qualität lässt sich umschalten.

## Sicherheit

* Passwörter bcrypt-gehasht, Sitzungen per signiertem HttpOnly/SameSite-Strict-Cookie, Login- und Kopplungs-Ratenlimit, Geräte-Geheimnisse nur als Hash gespeichert.
* Nur der Besitzer eines freigegebenen Geräts kann sich verbinden; Gerät entfernen trennt den Agent sofort und löscht dessen Kopplung.
* Der Relay-Server sieht den Datenstrom (kein Ende-zu-Ende-Schutz) – also nur auf einem Server betreiben, dem du vertraust.
* Der Agent ist auf Dauerzugriff nach Freigabe ausgelegt. Eine Zustimmungsabfrage pro Sitzung gibt es noch nicht.

## Bekannte Grenzen

* **Bildübertragung:** H.264 mit Flusssteuerung und adaptiver Bitrate (30 Bilder/s). Auf dem Mac nativ (ScreenCaptureKit + VideoToolbox, keine Zusatzsoftware); unter Windows/Linux über **ffmpeg** (im PATH oder neben dem Agent; Hardware-Encoder nvenc/QSV/AMF werden automatisch genutzt, sonst libx264). Der Browser dekodiert per WebCodecs (Chrome/Edge/Safari/Firefox aktuell; nur über **https** oder localhost). Ohne ffmpeg oder ohne WebCodecs greift automatisch der JPEG-Modus (nur geänderte Bildbereiche).
* Sperr- und Anmeldebildschirm (und UAC-Dialoge) gehen nur unter Windows mit installiertem Dienst. Auf dem Mac und unter Linux muss der Rechner angemeldet und entsperrt sein.
* Der Mauszeiger ist der lokale Zeiger (keine Anzeige der Zeigerform des Zielrechners).
* Windows und Dateiübertragung sind getestet; **Linux- und macOS-Eingabe (Maus/Tastatur) sind implementiert, aber noch nicht auf echten Geräten geprüft.**

## Entwickeln

```powershell
go build ./...           # alles
.\build.ps1              # Release-Binaries in dist\
```
