# AGENTS.md — instrukce pro AI asistenty a nové vývojáře

## Mapa

```
cmd/hlas/            vstupní bod: server + CLI (backup, moderator, seed-test, purge-test, ai-symmetry)
internal/rank/       čisté funkce řazení a adaptivní hranice (bez I/O)
internal/store/      jediné místo se SQL; migrations/*.sql (embed)
internal/mod/        pravidla, priorita hlášení, AI klasifikátor, prompt, e-mail, testy symetrie
internal/auth/       PBKDF2 hesla, TOTP
internal/web/        HTTP handlery, šablony (templates/), statické soubory (static/)
tests/e2e/           prohlížečový test (Playwright)
deploy/              Caddy, systemd, zálohy, instalační skript
docs/                architektura, nasazení, kompatibilita, výsledky testů
```

## Nepřekročitelné

1. Skóre skrytého příspěvku nesmí opustit `store` jinak než přes `Post.PublicScore()`. Žádné nové řazení podle skóre, které zahrnuje skryté příspěvky.
2. Žádný kód nesmí odstranit obsah bez lidského rozhodnutí (`Store.Decide`, `DecideAppeal`, `RemoveAfterAppeal`, nebo smazání autorem).
3. Výstup AI je jen data. Nikdy z něj nedělejte akci.
4. SQL jen s placeholdery. Do SQL nikdy nevkládejte vstup uživatele.
5. Neukládejte IP adresy, User-Agent ani surový token prohlížeče.
6. Žádné externí zdroje, inline skripty ani inline styly (CSP to rozbije).
7. Stránky musí fungovat bez JS; JS je jen vylepšení (ES5).
8. Tajemství jen z proměnných prostředí.
9. Testovací data jen s `is_test=1` a jen ve vývoji.

## Konvence

- Standardní knihovna přednostně. Jediná závislost: `modernc.org/sqlite` (čisté Go, bez cgo → snadná křížová kompilace).
- Chyby uživateli česky, logy anglicky, bez osobních údajů.
- Po změně spusťte `gofmt -w . && go vet ./... && go test ./...`.
- Nové parametry algoritmu označte jako EXPERIMENTÁLNÍ a doplňte `ALGORITHM.md`.
