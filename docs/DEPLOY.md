# Nasazení

> ⚠ **Finanční a právní rozhodnutí jsou na provozovateli.** Tento návod nic nezakládá ani nespouští. Před veřejným spuštěním doplňte identifikaci provozovatele a nechte právní dokumenty zkontrolovat.

## Lokálně (jeden příkaz)

```sh
go run ./cmd/hlas            # http://localhost:8080
```

Nic nekonfigurujete: databáze vznikne v `data/`, vývojové tajemství se vygeneruje do `data/dev-secret.key`.
Testovací data: `go run ./cmd/hlas seed-test` (označená, v produkci zakázaná).

## Kolik výkonu je potřeba

Měřeno (`go test -bench . ./internal/web/`, 4 vCPU, 5 000 příspěvků v DB):

| Operace | Propustnost |
|---|---|
| vykreslení feedu (gzip) | ~2 400 stránek/s |
| hlas (zápis do SQLite) | ~9 600 hlasů/s |

Odhad pro **500 000 registrovaných/měsíčních uživatelů**: při ~15 % denně aktivních a ~10 zobrazeních na osobu ≈ 750 000 stránek/den ≈ 9/s v průměru, ~100/s ve špičce. To je **desetina až setina** kapacity jednoho malého serveru. Přenos ≈ 5 kB/stránku → ~120 GB/měsíc. Databáze: řádově stovky MB za rok.

Úzké hrdlo nebude CPU ani SQLite, ale síťová dostupnost a DDoS — proto doporučujeme hosting s velkým objemem přenosu a případně CDN/ochranu před DDoS.

## Kde hostovat zdarma (stav ověřen 11/2026 — podmínky se mění, ověřte si je)

| Možnost | Výkon zdarma | Trvalý disk | Přenos | Verdikt |
|---|---|---|---|---|
| **Oracle Cloud Always Free (Ampere A1, ARM)** | dle zpráv od 15. 6. 2026 **2 OCPU / 12 GB RAM** (dříve 4/24; oficiální dokumentace je nejednoznačná) | až 200 GB block storage | 10 TB/měsíc | ✅ **doporučeno** — i 2 OCPU stačí s velkou rezervou |
| Google Cloud e2-micro | 0,25–2 vCPU, 1 GB RAM | 30 GB | **jen 1 GB/měsíc** do internetu | ❌ přenos nestačí pro veřejný web |
| Render free | sdílené, uspává se po 15 min | ❌ (SQLite by se ztrácela) | — | ❌ |
| Koyeb free | 512 MB | ❌ | omezený | ❌ |
| Fly.io | pro nové účty bez free tieru | — | — | ❌ |
| Vlastní hardware (Raspberry Pi 4/5) doma | stačí | ✅ | dle připojení | ⚠ funguje, ale veřejná IP, uptime a DDoS jsou problém |

**Doporučení:** Oracle Cloud Always Free + Caddy (automatické HTTPS). Rizika Oracle free:
- vyžaduje platební kartu k ověření (nic se neúčtuje, pokud zůstanete v limitech; **nepovolujte „Pay As You Go“, pokud nechcete riskovat platby**),
- Oracle může „nečinné“ Always Free instance odebrat (běžící web s provozem nečinný není),
- kapacita ARM bývá v některých regionech vyprodaná — zkuste region Frankfurt nebo Amsterdam (kvůli GDPR držte data v EU),
- **zálohy držte i mimo Oracle** (např. šifrovaně na jiného poskytovatele) — free účet není SLA.

Placená záloha plánu: běžný VPS v EU za ~100–150 Kč/měsíc (Hetzner CAX11, ARM) utáhne totéž.

### Doména

`.cz` doména stojí zhruba 150–300 Kč/rok (registrátoři CZ.NIC). Ověřte dostupnost např. `hlas.cz` na [nic.cz](https://www.nic.cz/whois/). Zdarma lze začít se subdoménou typu `hlas.duckdns.org` (DuckDNS) — Caddy pro ni HTTPS certifikát získá také.

## Oracle Cloud krok za krokem

1. Založte účet na cloud.oracle.com, domovský region v EU (Frankfurt / Amsterdam).
2. Compute → Create instance → Image **Ubuntu 24.04**, Shape **VM.Standard.A1.Flex**, 2 OCPU / 12 GB (nebo kolik limit dovolí). Vložte svůj SSH klíč.
3. Networking → Security List → povolte příchozí TCP 80 a 443. Na serveru také: `sudo iptables -I INPUT -p tcp -m multiport --dports 80,443 -j ACCEPT && sudo netfilter-persistent save` (Ubuntu image od Oracle má vlastní iptables pravidla).
4. U domény nastavte záznam `A` na veřejnou IP instance.
5. Na svém počítači sestavte binárku a nahrajte repozitář:
   ```sh
   make build-arm64
   scp -r dist deploy ubuntu@IP:~/hlas/
   ```
6. Na serveru:
   ```sh
   cd ~/hlas && sudo DOMAIN=vase-domena.cz sh deploy/install.sh dist/hlas-linux-arm64
   sudo nano /etc/hlas/env          # doplňte OPERATOR_*, případně SMTP_*
   sudo systemctl restart hlas
   ```
7. Vytvořte moderátora (heslo a TOTP se zobrazí jen jednou):
   ```sh
   sudo -u hlas sh -c 'cd /var/lib/hlas && set -a && . /etc/hlas/env && hlas moderator add jmeno admin'
   ```
   Pro přezkumy potřebujete **alespoň dva** lidi (přezkum nesmí dělat ten, kdo rozhodl).

`install.sh` vytvoří uživatele `hlas`, systemd službu s omezenými právy, `/etc/hlas/env` s náhodným `HLAS_SECRET`, nastaví Caddy a denní zálohu ve 3:17.

## Docker

```sh
docker build -t hlas .
docker run -d -p 127.0.0.1:8080:8080 -v hlas-data:/data --env-file .env --restart unless-stopped hlas
```

Před image patří reverzní proxy s HTTPS (Caddy). V tomto prostředí nebyl k dispozici Docker daemon; build image ověřuje CI (`.github/workflows/ci.yml`, job `docker`).

## HTTPS

- Caddy získá a obnovuje certifikáty Let's Encrypt automaticky (`deploy/Caddyfile`).
- Aplikace v produkci posílá HSTS a cookies `Secure`; vyžaduje `HLAS_BASE_URL=https://…`.
- Nastavte `HLAS_TRUST_PROXY=xff` (za Caddy) nebo `cloudflare` (za Cloudflare proxy), jinak by rate limit viděl jen IP proxy.
- **TLS neoslabujeme** kvůli starým zařízením (viz COMPATIBILITY.md).

## Zálohy a obnova

```sh
hlas backup /cesta/zaloha.db              # konzistentní online záloha (VACUUM INTO)
sudo sh deploy/restore.sh /var/lib/hlas/backups/hlas-….db.gz
```

Cron záloha (`deploy/backup.sh`) drží 14 dní. **Kopírujte zálohy mimo server** (restic/rclone se šifrováním). Zálohy obsahují nahlášený obsah a kontakty oznamovatelů — zacházejte s nimi jako s osobními údaji.

Spolu s databází zálohujte `/etc/hlas/env` (obsahuje `HLAS_SECRET`; bez něj by po obnově každý mohl hlasovat znovu).

## Migrace databáze

Migrace (`internal/store/migrations/*.sql`) se aplikují automaticky při startu v transakci. Před aktualizací vždy udělejte zálohu.

## Automatické nasazení z GitHubu (CI/CD)

GitHub Actions web nehostují (úlohy běží max. 6 h a provoz serveru zakazují podmínky), ale umí ho po každém úspěšném CI nahrát na váš server: `.github/workflows/deploy.yml`. Postup:

1. Server jednou připravte podle návodu výše (`deploy/install.sh`).
2. Vytvořte samostatný SSH klíč: `ssh-keygen -t ed25519 -f hlas-deploy -N ""`, veřejnou část přidejte na server do `~/.ssh/authorized_keys`.
3. V repozitáři: Settings → Secrets and variables → Actions → přidejte `DEPLOY_HOST`, `DEPLOY_USER`, `DEPLOY_SSH_KEY` (obsah `hlas-deploy`) a `DEPLOY_KNOWN_HOSTS` (výstup `ssh-keyscan -t ed25519 IP`); proměnnou `DEPLOY_ARCH` = `arm64`.

Každý push do `main` pak: CI otestuje → sestaví binárku → záloha DB → výměna binárky → restart → kontrola `/healthz`; když selže, automaticky se vrátí předchozí verze. Bez nastavených secrets se krok přeskočí.

## Aktualizace ručně

```sh
make build-arm64 && scp dist/hlas-linux-arm64 ubuntu@IP:/tmp/
ssh ubuntu@IP 'sudo /usr/local/bin/hlas-backup && sudo install -m755 /tmp/hlas-linux-arm64 /usr/local/bin/hlas && sudo systemctl restart hlas'
```

## Přechod na PostgreSQL (budoucí)

Veškeré SQL je v `internal/store`. Specifické pro SQLite jsou jen: FTS5 (`posts_fts`), `VACUUM INTO`, `INSERT OR IGNORE`, `WITHOUT ROWID` — označené komentářem `sqlite-specific`. Při migraci: nahradit driver, FTS5 → `tsvector` s `unaccent`, `INSERT OR IGNORE` → `ON CONFLICT DO NOTHING`. Pro jednu instanci to není potřeba.

## Instalace PWA

Uživatelský návod je na `/instalace`:
- **iPhone/iPad (Safari):** Sdílet → Přidat na plochu.
- **Android (Chrome):** ⋮ → Nainstalovat aplikaci.

Podmínky instalace splněny: HTTPS, `manifest.webmanifest` (ikony 192/512 + maskable), service worker. Service worker se registruje jen přes HTTPS.
