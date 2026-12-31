# ROADMAP — Ol1nLLM

Flutter appka: chat s LLM a RAG personami + Image/Music/Voice/Video/Story Studio nad SPARKem za Cloudflare Access.

Rozdíl mezi plánem a skutečným stavem k **1. 1. 2027**, ověřeno proti hlavní větvi repa. Co z repa ověřit nejde, je označené „neověřeno“.

## Stav

- Stav: aktivní (v1.42.0)
- Poslední commit 2026-12-31 (release 1.42.0)
- Sdílené balíčky: žádné; chybí Ol1n Pass, telemetrie, žádost o hodnocení

## Zbývá

- [x] „Rozhýbat podle videa“: M1 server a M2 appka hotové, vydáno v 1.42.0 (engine VACE control)
- [ ] „Rozhýbat podle videa“: M0 měření Wan 2.2 Animate vs. VACE a potvrzení enginu, ověření 90 MB přes tunel, akceptace na iPhonu i Pixelu, M3 doladění (`docs/plan-pohyb-podle-videa.md`)
- [ ] Inpainting: M4 mask editor UI je kód hotový, ověření na zařízení; M5 experiment LoRA × flux-fill a ladění `variantCount` (`PLAN-inpainting.md`)
- [ ] Videostudio: M5 (zbytek mimo `order: smooth`) a doladění; „Doplň díry“ jen připraví spec, běh spouští uživatel (`docs/plan-video-studio.md`)
- [ ] Právník: fáze C připravená, nehotová (A–B a D hotové) (`docs/plan-pravnik.md`)
- [ ] VRAM: fáze 2–4 (t5xxl fp8, GGUF, cache politika ComfyUI) čekají na přístup k serveru (`docs/vram-plan.md`)
- [ ] Styly: vlna 7 a umělecké styly, dialekty až po ablaci (`docs/plan-styles-wave7.md`, `docs/plan-artist-styles.md`) (neověřeno proti kódu)
- [ ] Zařízení: 3D viewer, repose a kadeřník čekají na ověření na zařízení a release (`../MangaPrompts/Prompts/01`, `02`, `05`) (neověřeno)

## Údržba

Po milníku odškrtni hotové, doplň nové a oprav datum. Podrobnosti patří do plánů, tady je jen výtah.
