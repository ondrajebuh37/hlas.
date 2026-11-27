# Přispívání

Díky za zájem. hlas. stojí na principu **„build less, build better“** — nejlepší PR často kód ubírá.

## Než začnete

- U větší změny nejprve otevřete issue. Novou funkci obhajte konkrétní potřebou, ne tím, že ji mají jiné sociální sítě.
- Přečtěte `AGENTS.md` (konvence), `ALGORITHM.md` a `GOVERNANCE.md` (co nelze měnit bez diskuse).

## Vývoj

```sh
go run ./cmd/hlas          # http://localhost:8080, bez konfigurace
go run ./cmd/hlas seed-test  # testovací data (jen vývoj, označená)
go test ./...              # testy
make e2e                   # prohlížečové testy (node + playwright)
```

Požadavky: Go podle `go.mod`. Žádný build krok pro frontend.

## Pravidla pro PR

- `gofmt`, `go vet`, `go test -race ./...` musí projít (CI to kontroluje).
- Nová funkce = test. Oprava chyby = test, který chybu zachytí.
- Žádné nové závislosti bez zdůvodnění v PR (velikost, údržba, bezpečnost, licence).
- Žádný externí zdroj (font, skript, CDN, analytika).
- Stránky musí fungovat bez JavaScriptu.
- Komentáře vysvětlují **proč**, ne co.
- Uživatelské texty česky; kód a komentáře anglicky.
- Změna ukládaných dat → aktualizujte `PRIVACY.md` a komentář v migraci.
- Databáze: nová migrace `internal/store/migrations/NNNN_popis.sql`, vydané migrace se nemění.

## Licence

Příspěvkem souhlasíte s jeho zveřejněním pod AGPL-3.0.
