# SECURITY.md

## Hlášení zranitelností

Zranitelnosti prosím **nehlaste veřejným issue**. Použijte GitHub „Report a vulnerability“ (Security Advisories) v tomto repozitáři nebo bezpečnostní kontakt provozovatele instance (`/provozovatel`). Odpovíme do 7 dnů. Prosíme o 90 dní na opravu před zveřejněním.

## Threat model

### Aktiva

1. **Integrita veřejné diskuse** — obsah nesmí být odstraněn bez lidského rozhodnutí; hlasování nesmí být snadno manipulovatelné.
2. **Soukromí uživatelů** — nesmí vzniknout politický profil.
3. **Administrátorský přístup** — kdo jej má, může odstraňovat obsah.
4. **Dostupnost.**

### Útočníci

| Útočník | Cíl | Schopnosti |
|---|---|---|
| Spammer / bot | reklama, podvody | skripty, mnoho IP |
| Manipulátor hlasování | zvednout/potopit názor | více prohlížečů, VPN, koordinace lidí |
| Koordinovaná skupina nahlašovatelů | umlčet názor | mnoho hlášení v krátké době |
| Útočník na web | XSS, CSRF, krádež relace | škodlivý obsah, cizí weby |
| Útočník na administraci | převzít moderaci | hádání hesla, phishing, krádež cookie |
| Útočník proti AI | prompt injection | text nahlášeného obsahu |
| Útočník s kopií DB (únik zálohy) | profilování uživatelů | offline analýza |
| DoS na aplikační vrstvě | nedostupnost | mnoho požadavků |

### Opatření a jejich testy

| Hrozba | Opatření | Kód | Test |
|---|---|---|---|
| **XSS** | `html/template` (kontextové escapování); vlastní `renderBody` escapuje vše a generuje jen `<a>`/`<br>`; odkazy jen http/https; CSP `default-src 'none'; script-src 'self'` bez `unsafe-inline`; žádné inline handlery | `web/render.go`, `web/server.go` | `TestXSSAndInputValidation`, `TestRenderBody`, `TestSecurityHeaders`, `TestAccessibilityAndNoJS` (inline handlery) |
| **SQL injection** | výhradně parametrizované dotazy; FTS dotaz skládán z citovaných termů; jediný dynamický název tabulky je jedna ze dvou konstant | `store/*` | `TestSearchDiacriticsAndInjection`, `TestSQLInjectionInputs` |
| **CSRF** | podepsaný formulářový token vázaný na prohlížeč; kontrola Origin/Referer; anonymní token jen se shodným Origin/Referer; cookie `SameSite=Lax`; admin: token relace + `SameSite=Strict` | `web/identity.go`, `web/admin.go` | `TestCSRF`, `TestAdminFlow` |
| **Clickjacking** | `frame-ancestors 'none'`, `X-Frame-Options: DENY` | `web/server.go` | `TestSecurityHeaders` |
| **Open redirect** | `safeBack` jen lokální cesty | `web/handlers.go` | `TestOpenRedirect` |
| **Spam / boti** | rate limit na IP i prohlížeč; honeypot; minimální doba vyplnění formuláře 2 s; duplicitní obsah 24 h; max. 3 odkazy | `web/*`, `store/posts.go` | `TestAntiBot`, `TestCreateAndDuplicate` |
| **Manipulace hlasování** | 1 hlas/prohlížeč/příspěvek (PK); limit vydávání identit; skryté skóre; tlumená hranice | `store/votes.go`, `web/identity.go` | `TestVoteChangeRemoveDuplicate`, `TestNextThresholdStepLimit` |
| **Koordinované nahlašování** | hlášení nikdy automaticky neodstraní; deduplikace; nižší váha nových identit; detekce dávky (10 hlášení / 10 min) → strop bonusu + upozornění; dříve ponechaný obsah bez bonusu | `mod/rules.go`, `store/moderation.go` | `TestReportGroupingDedupeAndNoAutoRemoval`, `TestCoordinatedReportingFlag` |
| **Zneužití API** | JSON jen pro hlasování (stejné kontroly jako formulář); limit těla 32 kB; limity rychlosti | `web/server.go` | `TestBodyLimit` |
| **Únos relace (admin)** | 256bit token, v DB jen SHA-256; `HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/admin`; nečinnost 1 h, max. 12 h; odhlášení maže na serveru | `web/admin.go`, `store/admin.go` | `TestAdminFlow`, `TestLockoutAndSessions` |
| **Prolomení admin hesla** | generované heslo, PBKDF2-SHA256 600k; povinné TOTP; zámek po 5 pokusech na 15 min; limit 10 pokusů / 15 min / IP; jednotná chybová hláška; dummy hash proti časovému útoku | `auth/`, `web/admin.go` | `TestPassword`, `TestTOTPRFCVectors`, `TestLoginBruteForce` |
| **Oddělení oprávnění** | přezkum smí jen role `admin` a jiný člověk než původní rozhodovatel; auditní log | `store/moderation.go` | `TestDecisionAppealSeparationOfDuties`, `TestAdminFlow` |
| **Únik admin údajů** | žádná tajemství v kódu; `.env` v `.gitignore`; e-mail neobsahuje obsah; admin stránky `no-store`, `noindex` | — | `TestAdminFlow`, `TestMailMinimal` |
| **Prompt injection** | AI je poradní a nemá žádné akce; obsah mezi náhodnými značkami, značky z obsahu odstraněny; striktní JSON schéma (neznámé klíče/kategorie zamítnuty); AI může prioritu jen zvýšit | `mod/ai.go`, `store/moderation.go` | `TestPromptInjectionContainment`, `TestParseAssessmentStrict`, `TestAICanOnlyRaisePriority` |
| **Profilování z uniklé DB** | klíče per objekt (HMAC token+objekt), surový token neuložen, žádné IP | `web/identity.go` | — (návrh, viz PRIVACY.md) |
| **DoS** | limit souběžných požadavků (503), časové limity serveru, limit hlaviček, rate limit, gzip předpočítaný, indexy pro všechna řazení, cache žebříčků | `web/server.go`, `cmd/hlas` | `BenchmarkFeedPage` |
| **Neviditelné znaky / RTL override** | odstraněny z textu | `web/handlers.go` | — |
| **Testovací data v produkci** | produkce odmítne start, pokud DB obsahuje testovací data; `seed-test` v produkci odmítnut | `cmd/hlas` | ručně ověřeno (TESTING.md) |

### Zbytkové riziko (známé)

- Rozhodný útočník s mnoha IP adresami a prohlížeči může hlasovat opakovaně. Bez sběru osobních údajů to nelze vyloučit.
- Rate limity jsou v paměti jedné instance; při více instancích je nutné sdílené úložiště.
- Volume-based DoS (síťová vrstva) aplikace neřeší — to je úkol hostingu/CDN.
- PBKDF2 je slabší proti GPU než argon2id (volba kvůli nulovým závislostem; zmírněno TOTP).
- Není provedeno nezávislé bezpečnostní testování (pentest).

## Bezpečné výchozí nastavení

- V produkci je povinný `HLAS_SECRET` a `HLAS_BASE_URL` s `https://`; zapne se HSTS a `Secure` cookies.
- Žádný výchozí administrátor; účet se vytváří příkazem `hlas moderator add` s generovaným heslem.
- Systemd jednotka (`deploy/hlas.service`) běží jako neprivilegovaný uživatel s omezeným souborovým systémem.
- Docker image: distroless, `nonroot`.
