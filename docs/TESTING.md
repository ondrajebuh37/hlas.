# Testy a jejich výsledky

## Jak spustit

```sh
go test ./...                  # unit + integrační (HTTP bez JS) testy
go test -race ./...            # totéž s detektorem souběhu
make e2e                       # prohlížečové testy (node + playwright + chromium)
go test -run x -bench . ./internal/web/   # výkon
AI_ENDPOINT=… AI_MODEL=… go test -run Live ./internal/mod/   # symetrie skutečného AI modelu
```

## Výsledky (27. 11. 2026, Go 1.26, Linux amd64)

- `go test -race ./...`: **49 testů prošlo, 0 selhalo, 1 přeskočen**.
  - Přeskočen: `TestSymmetryLiveModel` — vyžaduje AI endpoint, **nebyl spuštěn proti žádnému modelu**.
- `make e2e`: **8/8 prošlo** (bez JS, s JS, 4 šířky, klávesnice, PWA manifest).
- Velikost startovní obrazovky (gzip, 30 příspěvků): HTML 3,5 kB + CSS 2,0 kB + JS 1,2 kB = **6,8 kB** (cíl < 50 kB).
- Výkon (4 vCPU): feed ~2 400 stránek/s, hlasování ~9 600/s.
- Ručně ověřeno: produkce odmítne start bez `HLAS_SECRET`, s testovacími daty v DB; `seed-test` v produkci odmítnut; `hlas backup` + `purge-test` na záloze.

## Pokrytí požadavků

| Oblast | Testy |
|---|---|
| Publikování | `TestNoJSFullFlow`, `TestCreateAndDuplicate`, e2e |
| Hlasování, změna, odebrání, duplicita | `TestVoteChangeRemoveDuplicate`, `TestVoteToggleAndChange` |
| Skrývání skóre, únik | `TestScoreHiddenUntilThresholdAndNeverRehidden`, `TestHiddenScoreNeverLeaks`, `TestHiddenScoreDoesNotAffectOrdering` |
| Adaptivní hranice | `TestRawThresholdPhases`, `TestThresholdMonotoneAndBounded`, `TestNextThresholdStepLimit`, `TestAdaptiveThreshold`, `TestThresholdDropRevealsEqually` |
| Řazení | `TestHot*`, `TestSorting` |
| Nahlašování, koordinace | `TestReportGroupingDedupeAndNoAutoRemoval`, `TestSingleSevereReportTopPriority`, `TestCoordinatedReportingFlag`, `TestPriorityRules` |
| Moderátorská rozhodnutí, přezkum | `TestDecisionAppealSeparationOfDuties`, `TestAdminFlow` |
| Politická symetrie | `TestPromptSymmetry`, `TestSymmetryHarnessDetectsBias`, (`TestSymmetryLiveModel`) |
| AI / prompt injection | `TestParseAssessmentStrict`, `TestPromptInjectionContainment`, `TestAICanOnlyRaisePriority`, `TestHTTPClassifier` |
| Bezpečnost | `TestCSRF`, `TestXSSAndInputValidation`, `TestSQLInjectionInputs`, `TestOpenRedirect`, `TestAntiBot`, `TestBodyLimit`, `TestSecurityHeaders`, `TestLoginBruteForce`, `TestLockoutAndSessions`, `TestPassword`, `TestTOTPRFCVectors` |
| Bez JavaScriptu | `TestNoJSFullFlow`, `TestAccessibilityAndNoJS`, e2e |
| Responzivita | e2e (320–1280 px) |
| Přístupnost | `TestAccessibilityAndNoJS` (lang, jeden h1, popisky polí, žádné inline handlery), e2e klávesnice |
| Výkon | `TestPerformanceBudget`, `BenchmarkFeedPage`, `BenchmarkVote` |
| PWA | `TestStaticAssetsAndPWA`, e2e |

## Co testováno není

- Skutečný AI model (symetrie, přesnost).
- Odeslání e-mailu přes skutečný SMTP server (testována jen sestavená zpráva a limit).
- Fyzická zařízení (iPhone, Android, konzole) — viz COMPATIBILITY.md.
- Automatizovaný audit přístupnosti nástrojem typu axe; kontrast barev ověřen jen vizuálně (černobílá paleta).
- Docker image (v prostředí vývoje nebyl daemon; ověřuje CI).
- Zátěžový test přes síť a dlouhodobý provoz.
