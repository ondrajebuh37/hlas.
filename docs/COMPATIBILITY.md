# Kompatibilita

Uvádíme jen to, co bylo **skutečně otestováno**. Ostatní je odhad a je tak označeno.

## Otestováno (27. 11. 2026)

| Prostředí | Jak | Výsledek |
|---|---|---|
| Chromium (Playwright), desktop 1280 px, světlý i tmavý režim | `tests/e2e/e2e.js` | ✅ |
| Chromium, šířky 320 / 375 / 768 / 1280 px | test přetečení stránky | ✅ bez vodorovného posunu |
| Chromium **s vypnutým JavaScriptem** | publikování, hlasování, komentář, nahlášení | ✅ |
| Chromium s JS | hlasování bez reloadu, bez chyb v konzoli | ✅ |
| Klávesnice | první Tab = „Přeskočit na obsah“ | ✅ |
| **w3m** (textový prohlížeč) | výpis stránky a formulářů | ✅ čitelné, formuláře dostupné |
| **lynx** (textový prohlížeč) | výpis stránky a formulářů | ✅ |
| HTTP klient bez JS (Go testy) | všechny toky | ✅ |

## Neotestováno — odhad

| Zařízení | Odhad | Poznámka |
|---|---|---|
| iPhone Safari (iOS 15+) | pravděpodobně ✅ | standardní HTML/CSS; PWA přes „Přidat na plochu“ |
| Android Chrome | pravděpodobně ✅ | rendering je Chromium, otestováno výše; instalace PWA neověřena na zařízení |
| Firefox, Safari desktop | pravděpodobně ✅ | bez neobvyklých API |
| PS5, Xbox Series (vestavěný prohlížeč) | nejisté | moderní prohlížeče založené na WebKit/Chromium; nebylo k dispozici |
| PS Vita, PS3 | ⚠ pravděpodobně ❌ přes HTTPS | staré prohlížeče nepodporují TLS 1.2+ ani moderní šifry |
| PSP | ❌ přes HTTPS | NetFront podporuje nejvýše SSL 3/TLS 1.0 |

**Rozhodnutí:** TLS neoslabujeme (min. TLS 1.2 dle výchozího nastavení Caddy). Stránky samotné jsou extrémně jednoduché (bez JS, bez flexboxu jsou stále čitelné), takže by fungovaly na starých prohlížečích přes HTTP — to ale v produkci nenabízíme kvůli bezpečnosti. Pokud by provozovatel chtěl starým zařízením vyhovět, jediná bezpečná cesta je samostatná instance jen pro čtení; neimplementováno.

## Technické předpoklady pro starší prohlížeče

- JS je ES5 a celý volitelný; bez `fetch` se použije obyčejný formulář.
- CSS používá flexbox a grid jen pro rozložení; bez nich se obsah zobrazí pod sebou.
- `<details>` v prohlížečích bez podpory zobrazí formulář rovnou rozbalený.
- Žádné webfonty, žádné obrázky v obsahu.
