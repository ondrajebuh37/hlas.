# hlas.

**Každý má hlas.**

Minimalistický český veřejný prostor pro názory, informace a diskusi. Bez reklam, bez sledování, bez profilování, bez účtů. Otevřený kód, veřejné algoritmy.

![hlas. na mobilu a počítači](docs/screenshots/desktop-light.png)

## Co umí

- krátké textové příspěvky s odkazem, volitelnou přezdívkou nebo anonymně,
- hlasování ▲ / ▼ (lze změnit i odebrat), skóre se skrývá, dokud příspěvek nezíská dost hlasů,
- řazení: nejnovější, relevantní, nejlepší dnes / týden / měsíc — stejné pro všechny,
- komentáře, přímé odkazy, sdílení, vyhledávání, témata,
- nahlašování → lidská moderace s veřejným odůvodněním a možností přezkumu,
- funguje bez JavaScriptu, v textových prohlížečích, jako PWA na telefonu,
- startovní obrazovka ~7 kB (gzip).

Co záměrně **neumí**: profily, sledující, soukromé zprávy, notifikace, odznaky, nekonečné doporučování, reklamy.

## Rychlý start

```sh
go run ./cmd/hlas        # → http://localhost:8080
```

Potřebujete jen Go (verze v `go.mod`). Žádná konfigurace, žádný build frontendu.

```sh
go run ./cmd/hlas seed-test                 # označená testovací data (jen vývoj)
go run ./cmd/hlas moderator add jana admin  # účet moderátora (heslo + TOTP)
go test ./...                               # testy
```

Administrace: `/admin`.

## Dokumentace

| | |
|---|---|
| [ALGORITHM.md](ALGORITHM.md) | vzorce řazení a skrývání skóre, zdůvodnění, testy |
| [MODERATION.md](MODERATION.md) | pravidla, proces hlášení, AI modul |
| [PRIVACY.md](PRIVACY.md) | co se ukládá, proč a jak dlouho; kompromis anonymita × duplicitní hlasy |
| [SECURITY.md](SECURITY.md) | threat model, opatření, hlášení zranitelností |
| [GOVERNANCE.md](GOVERNANCE.md) | správa projektu, neměnné závazky, financování |
| [docs/DEPLOY.md](docs/DEPLOY.md) | nasazení (i zdarma), HTTPS, zálohy, PWA |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | architektonická rozhodnutí, volba licence |
| [docs/TESTING.md](docs/TESTING.md) | výsledky testů a co testováno není |
| [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md) | otestovaná zařízení |
| [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md) | jak přispívat |

## Technologie

Go (standardní knihovna) + SQLite (`modernc.org/sqlite`, čisté Go — jediná závislost). Server-side HTML, vanilla CSS, ~3 kB volitelného JS. Jedna statická binárka pro amd64 i arm64.

## Stav a známá omezení

MVP verze 0.1.0. Před veřejným spuštěním:

- ⚠ **Právní dokumenty** (pravidla, soukromí, podmínky) jsou **pracovní návrhy** a vyžadují kontrolu právníkem (GDPR, DSA, české právo).
- ⚠ Je nutné doplnit **identifikaci provozovatele** a informace o financování.
- Jeden hlas na **prohlížeč**, ne na osobu — vědomý kompromis ve prospěch soukromí.
- AI modul nebyl otestován proti skutečnému modelu (testy symetrie připraveny).
- Fyzická zařízení (iPhone, Android, konzole) nebyla testována; viz COMPATIBILITY.md.
- Parametry algoritmu jsou experimentální.

## Licence

[AGPL-3.0](LICENSE). Kdo provozuje upravenou verzi jako veřejnou službu, musí zveřejnit její zdrojový kód. Zdůvodnění v [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#adr-8-licence-agpl-30).
