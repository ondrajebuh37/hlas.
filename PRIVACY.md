# PRIVACY.md — technická dokumentace ochrany soukromí

> Technický popis pro auditory a provozovatele. Uživatelská verze je na `/soukromi`.
> **Nejde o právní posouzení souladu s GDPR.** Před spuštěním je nutná kontrola odborníkem.

## Zásada

Ukládáme jen to, bez čeho služba nefunguje. Každý sloupec v `internal/store/migrations/` má komentář s účelem.

## Co se ukládá

| Údaj | Kde | Účel | Doba uložení | Kdo má přístup |
|---|---|---|---|---|
| Text, odkaz, přezdívka, hashtagy, země (prostor), čas příspěvku/komentáře | `posts`, `comments`, `post_tags`, `tags` | samotný obsah | do smazání autorem (text se okamžitě vymaže) nebo moderací | veřejně |
| Tripcode (4 znaky) | `posts.tripcode` | odlišení stejné přezdívky z různých prohlížečů (proti vydávání se za jiného) | s obsahem | veřejně |
| `author_key` + `nonce` | `posts`, `comments` | ověření „to je můj příspěvek“ (smazání, přezkum) | s obsahem | provozovatel (DB) |
| `content_hash` | `posts` | odmítnutí duplicitního spamu (24 h) | s obsahem | provozovatel |
| Hlas: `voter_key`, hodnota, čas | `votes` | 1 hlas/prohlížeč/příspěvek, změna hlasu | s příspěvkem; při smazání příspěvku autorem se smažou | provozovatel |
| Hlášení: kategorie, poznámka, `reporter_key`, stáří identity prohlížeče, čas | `reports` | moderace, deduplikace, odhalování koordinovaného nahlašování | s případem | moderátoři |
| Nepovinný kontakt oznamovatele | `reports.contact` | odpověď na formální oznámení (DSA čl. 16) | **180 dní**, pak automaticky vymazán (`Store.Purge`) | moderátoři |
| Obsah odstraněný moderací | `posts.body` (status `removed`) | přezkum (DSA čl. 20: 6 měsíců), zákonné žádosti | **180 dní** od rozhodnutí, pak text vymazán | moderátoři |
| Moderátoři: jméno, hash hesla (PBKDF2), TOTP tajemství, role | `moderators` | přihlášení do administrace | do odebrání | provozovatel |
| Admin relace: SHA-256 tokenu, CSRF, časy | `admin_sessions` | přihlášení | max. 12 h | — |
| Auditní záznam moderace | `mod_log` | odpovědnost moderátorů | trvale | moderátoři |
| Denní hranice skóre | `thresholds` | transparentnost algoritmu | trvale | veřejně |
| Cookie `z` (kód země) | jen v prohlížeči | vlastní volba země na `/zeme`; nastaví se **jen** po kliknutí | 400 dní | nikdo kromě prohlížeče |

## Poloha

Poloha slouží **jen** k předvýběru země (vlajka nahoře) a ničemu jinému. Aplikace sama žádnou databázi poloh nemá a IP adresu nepřekládá: zemi čte z hlavičky, kterou přidá důvěryhodná proxy (např. `CF-IPCountry` od Cloudflare), jen pokud ji provozovatel výslovně povolí (`HLAS_TRUST_PROXY=cloudflare` nebo `HLAS_GEO_HEADER`). Bez proxy se použije jazyk prohlížeče. Hodnota se použije pro jeden požadavek a **nikam se neukládá ani neloguje**; cookie `z` vznikne jen vlastní volbou.

## Co se neukládá

- **IP adresy** — pouze v operační paměti pro limity rychlosti (`internal/web/ratelimit.go`), okno max. 1 h, nikdy na disk ani do logu. Ukázkový `deploy/Caddyfile` vypíná přístupové logy reverzní proxy.
- User-Agent, otisk zařízení (fingerprinting), poloha (viz výše), historie prohlížení, doporučovací profily.
- E-mail ani jméno autorů. Nejsou účty.
- Žádné externí skripty, fonty, analytika, CDN — CSP `default-src 'none'` to vynucuje i technicky.

## Identita prohlížeče (hlasování bez účtů)

1. Při první **akci** (hlas, příspěvek, komentář, hlášení) dostane prohlížeč cookie `h` = 16 náhodných bajtů + čas vydání, podepsané HMAC. Pouhé čtení cookie nenastaví.
2. Surový token se **nikde neukládá**. Do DB jdou jen odvozené klíče:
   - `voter_key = HMAC(secret, "vote" | token | post_id)`
   - `author_key = HMAC(secret, "author" | token | nonce)` (nonce náhodný pro každý příspěvek)
   - `reporter_key = HMAC(secret, "report" | token | cíl)`
3. Protože každý klíč zahrnuje konkrétní objekt, **z databáze nelze poskládat hlasovací historii jednoho prohlížeče** — ani se znalostí `HLAS_SECRET`. K propojení je potřeba samotný token, který zná jen prohlížeč. To je ochrana proti politickému profilování v případě úniku databáze.
4. Cookie: `HttpOnly`, `SameSite=Lax`, `Secure` v produkci, platnost 400 dní.

## Kompromis: anonymita × ochrana před vícenásobným hlasováním

**Nezaručujeme jeden hlas na osobu.** Kdo smaže cookies, použije anonymní okno nebo jiný prohlížeč, získá novou identitu a může hlasovat znovu.

Zmírnění bez sběru osobních údajů:

| Opatření | Účinek | Cena |
|---|---|---|
| Vydávání nových identit max. 30/h z jedné IP (paměť) | jeden stroj nemůže rychle „nafarmit“ stovky hlasů | uživatelé za CGNAT sdílí limit |
| Max. 60 hlasů/min na prohlížeč, 600/min na IP | brzdí skripty | — |
| Skrytí skóre do hranice | méně motivace manipulovat čerstvé příspěvky | — |
| Tlumená adaptivní hranice | nafouknutá aktivita hranici posune jen pomalu | — |

Silnější ochrana (účty s ověřením telefonu, BankID, otisk zařízení) by vyžadovala sběr osobních údajů nebo sledování. Odmítáme ji vědomě. Pokud by manipulace byla prokázána jako vážný problém, je nutné o změně rozhodnout veřejně (GOVERNANCE.md).

## Meze anonymity

„Anonymní“ znamená **anonymní vůči ostatním uživatelům**. Provozovatel serveru, hosting a případná CDN technicky vidí IP adresy při přenosu; orgány mohou v zákonem stanovených případech žádat součinnost. Protože IP neukládáme, nemáme je co vydat zpětně.

## Tajemství

`HLAS_SECRET` (min. 32 bajtů) podepisuje cookies a odvozuje klíče. Únik umožní padělat cookies (hlasovat „za kohokoli“ není možné — tokeny jsou náhodné), ale neumožní propojit hlasy. Změna tajemství zneplatní všechny identity (každý by mohl hlasovat znovu), proto ji provádějte jen při kompromitaci.

## Volitelné externí služby

| Služba | Zapnutí | Jaká data odcházejí |
|---|---|---|
| SMTP | `SMTP_HOST` | číslo případu, kategorie, odkaz do administrace — **bez obsahu** |
| AI klasifikace | `AI_ENDPOINT` | text nahlášeného obsahu. Doporučujeme **lokální** model (Ollama, llama.cpp). U externího poskytovatele je nutná smlouva o zpracování a posouzení přenosu mimo EU. |
| CDN (např. Cloudflare) | mimo aplikaci | CDN vidí IP adresy a obsah provozu. Volba provozovatele; uvést v zásadách. |
