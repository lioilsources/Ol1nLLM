# Plán: Rozhýbat podle videa (pohyb z nahraného videa na obrázek)

Plán pro Claude Code (Opus). Dvě repa: server v **video-stack** (`serve.py`,
`chain.py`, `tools/drive.py`, běží na SPARKu jako `video-api`) a appka
v **Ol1nLLM** (tohle repo). Cíl: v Image Studiu přibude k obrázku volba
**„Podle videa“**. Uživatel vybere video, postava z obrázku se rozhýbe stejně
jako člověk ve videu a výsledek je klip ve stromu jako u „Rozhýbat“.

Zadání uživatele (2026-12-31): *„chtěl bych přidat novou funkci/chip do Image
Studia, k obrázku uploaduji video, obrázek se začne pohybovat podle toho, jak
video.“*

Sepsáno 2026-12-31 po průzkumu obou rep a modelů na SPARKu. **[V]** = ověřeno
proti kódu, reportu nebo disku SPARKu, **[I]** = návrh nebo odhad, který má
implementace potvrdit měřením, nebo opravit.

## Shrnutí

- **Většina stavebnice už existuje.** Server umí „control beat“: pohyb z kostry
  řídicího klipu, vzhled z fotky (tance v nabídce Rozhýbat). Chybí jen cesta,
  kterou se k tomu dostane **video uživatele**: nahrání, odhad pózy per job,
  napasování kostry na postavu v obrázku a zvuk.
- **Dva kandidáti na engine, rozhodne měření (M0).** A: **Wan 2.2 Animate**,
  model přímo na tuhle úlohu (tělo i mimika, vlastní retarget), na SPARKu je
  stažený, ale nemá workflow. B: stávající **VACE control** s kostrou ze
  Sapiens2, který běží a má změřené slabiny. Plán neurčuje vítěze předem.
- **Appka se mění málo.** Nový způsob zadání ve stávajícím listu „Rozhýbat“,
  nahrání videa, nová pole na `GenNode`. Uzel, průběh, obnova po uspání,
  přehrávač i uložení jsou stávající video kolo.
- **Pořadí:** M0 měření → M1 server → M2 appka → M3 doladění. Appka nabídku
  ukáže, jen když ji katalog serveru ohlásí, takže pořadí nasazení nic nerozbije.

## 1. Co je dnes [V]

### 1.1 Appka (Ol1nLLM)

- `VideoService` (`lib/services/video_service.dart`): `POST /v1/video/jobs`
  s JSON `{scene | prompt+beats, image: base64, seed}`, pak `follow(jobId)`:
  poll po 5 s, `GenQueued` / `GenRunning(beat, beats)` / `GenVideoComplete`,
  stažení mp4 s kontrolou `mp4LooksComplete`. Po šesti neúspěšných dotazech
  `GenInterrupted` a provider se později napojí znovu.
- `ImageStudioNotifier.animate(sceneId)` a `animatePrompt(text, beats)`
  (`lib/providers/image_studio_provider.dart`): založí potomka
  `GenNode(isVideo: true, sceneId | videoBeats, seed)` a pustí `_runAsync`.
- List `_AnimateSheet` (`lib/screens/image_studio_screen.dart`): nahoře vlastní
  pohyb textem s délkou, pod ním scény. Vrací `_AnimateChoice`. Tlačítko na
  dlaždici se ukáže, když `availableScenes.isNotEmpty || videoCustom != null`.
- Katalog: `VideoCatalog { scenes, custom }` (`lib/models/video_scene.dart`).
  `custom` je volitelný: starší server ho nemá a appka pak textový pohyb skryje.
- **Past stavu:** `availableScenes`, `videoCustom` a další katalogy jsou
  app-scoped a každé místo, které staví `ImageStudioState` znovu, je musí
  přenést ručně (komentář u pole v provideru; ve verzi 1.12.0 kvůli tomu zmizelo
  tlačítko Rozhýbat). Přenos tanců hlídá `test/figure_test.dart`.
- Soubory uzlu jsou relativní jména pod `GenImage.baseDir` (`maskFileName`,
  `refFileName`, `videoFileName`); Hive drží jen cesty (invariant v `CLAUDE.md`).
- V `pubspec.yaml` už je `image_picker`, `file_picker`, `video_player`, `crypto`.

### 1.2 Server (video-stack)

- `serve.py`: `ThreadingHTTPServer`, jeden worker (GPU je sériová), stav
  v `jobs/<id>.json`. Tělo požadavku čte celé do paměti, strop `MAX_BODY`
  32 MiB. Před jobem kontrola volné GPU paměti (`MIN_FREE_GB` 12) a hláška,
  když ComfyUI neběží (noční režim 00–07).
- Vlastní pohyb je šablona `CUSTOM_TPL` (bez `photorealistic`, obrázek může být
  anime); `GET /scenes` k ní vrací `custom` s mezemi.
- **Control beat** (`chain.py`): `"control": "<id>"` vezme kostru
  `drive/<id>_pose.webm`, vzhled drží `control_model: vace` +
  `control_ref: original` (výchozí). Víc beatů nad jednou kostrou čte další
  výřezy (`control_start` se dopočítá, posun o `length − crossfade`); když má
  kostra míň snímků, než beat chce, `chain.py` skončí chybou.
- **Kostra z klipu** (`tools/drive.py pose`): ffmpeg na 16 fps, pak Sapiens2
  (výchozí) nebo DWPose, tělo a ruce bez obličeje, 480×832. Umí `--start`,
  `--length`, `--speed`, `--loop`. Dnes je to ruční nástroj, který zapisuje do
  repa.
- Wan: segment nejvýš 81 snímků (5,06 s při 16 fps), délka 4n+1; delší klip je
  řetěz beatů, montáž a RIFE na 32 fps dělá `chain.py`.

### 1.3 Co je změřeno (`video-stack/reports/phase4_identity.md`)

| zjištění | číslo |
|---|---|
| control beat kopíruje kostru snímek po snímku | ověřeno na 15 kostrách |
| vzhled: VACE + originál proti fun_control + handoff | tvář 0,66 proti 0,53 |
| velikost postavy v kostře řídí záběr a tím tvář | postava 66 % výšky: 0,11–0,21; 90 %: 0,26–0,30 |
| control beat proti textovému I2V | tvář ~0,25 proti ~0,5 |
| čas control beatu (VACE) | 165–205 s na 5 s klipu |
| rychlý pohyb při 16 fps maluje rozmazané končetiny | kostry tanců jedou na 0,65× tempa |

Report jako další krok jmenuje **„fit kostry na postavu ve fotce per job“**.
U videa od uživatele je to nutnost, ne vylepšení: člověk ve videu má jinou
velikost, polohu i proporce než postava v obrázku.

### 1.4 Wan 2.2 Animate na SPARKu

- Váhy `wan2.2_animate_14B_fp8_scaled_e4m3fn.safetensors`, LoRA
  `wan2.2_animate_14B_relight_lora_bf16` a `lightx2v_I2V_14B_480p_…rank64`,
  CLIP-ViT-H, `wan_2.1_vae`, `umt5_xxl` jsou v `models/`.
- Core node `WanAnimateToVideo` (ComfyUI v0.19.3): vstupy `reference_image`,
  `pose_video`, `face_video`, `clip_vision_output`, `continue_motion`,
  `continue_motion_max_frames` (5), `video_frame_offset`, `length` (77);
  volitelně `background_video` a `character_mask` (režim výměny postavy, ten
  tento plán nepoužívá).
- `ComfyUI-WanAnimatePreprocess`: `OnnxDetectionModelLoader`
  (`vitpose-l-wholebody.onnx`, `yolov10m.onnx` jsou v `models/detection`),
  `PoseAndFaceDetection` s volitelným **`retarget_image`** (přepočet proporcí
  podle referenčního obrázku) a výstupem `face_images`, `DrawViTPose`.
  Ukázkové workflow `example_workflows/WanAnimate_native_example_01.json`.
- V repu video-stack k tomu **žádné workflow není** (`ANIME_STORY_PLAN.md`:
  „stažený, ale bez workflow, rezerva“).

## 2. Rozhodnutí o enginu (M0)

| | A: Wan 2.2 Animate | B: VACE control (dnešní) |
|---|---|---|
| vstup pohybu | kostra ViTPose + výřezy obličeje | kostra Sapiens2 (tělo a ruce) |
| mimika | přenáší z `face_video` [I] | nepřenáší |
| proporce postavy | `retarget_image` v preprocesu [V vstup, I kvalita] | musí se doplnit vlastní fit (§4.4) |
| delší klip | okna po 77 snímcích s `continue_motion` | beaty po 81 snímcích, střih přejížďkou |
| stav v repu | bez workflow, bez čísel | hotové, změřené |
| čas a paměť na SPARKu | neznámé [I] | 165–205 s na 5 s |
| riziko | ONNX v ComfyUI venv jede jen na CPU (`docs/image-studio-inpaint.md`), preproces může být pomalý | tvář slabší, žádná mimika |

**Postup M0:** obě cesty na stejné sadě, čísla do
`video-stack/reports/phase6_drive.md`, vedle sebe slepená ukázková videa pro
Olina. Verdikt je návrh; výchozí engine potvrdí Olin jedním slovem.

- **Sada:** 3 obrázky (fotka celá postava, fotka do pasu, anime celá postava)
  × 4 řídicí klipy (tanec čelem se statickou kamerou; gesta a mluvení do pasu;
  rychlý pohyb s otočkou; video z telefonu na výšku s pohybem kamery).
  Klipy vlastní nebo vyrobené `drive.py t2v`, do repa nejdou (`drive/src/` je
  v `.gitignore`).
- **Metriky:** (a) věrnost pohybu: odhad pózy na výstupu proti řídicí kostře,
  průměrná odchylka kloubů normovaná výškou trupu a podíl snímků s úplnou
  detekcí; (b) identita u fotek: ArcFace proti zdroji (`tools/face_drift.py
  --video`, stupnice reportu fáze 4: ~0,6 pořád ona, pod 0,4 jiný člověk);
  u anime jen vizuálně, InsightFace stylizovanou tvář nedetekuje; (c) čas:
  preproces zvlášť, render na vteřinu výstupu, studený a teplý; (d) vady slovně: rozmazání, švy mezi okny, drift
  pozadí.
- **Tempo:** tanec zkusit na 1,0× i 0,65×. Výchozí musí být 1,0× (jinak
  nesedí zvuk); když je rozmazání na 1,0× nepřijatelné, řeší se to víc snímky
  (§7 M3), ne zpomalením.
- **Pravidlo návrhu:** A vyhrává, když má lepší věrnost pohybu, identitu
  nejvýš o 0,1 horší a čas nejvýš dvojnásobný. Když A na SPARKu neprojde
  (paměť, čas, kvalita), jede se B a A zůstává v reportu s důvodem.
- GPU jen přes `sparkctl` (lease nebo `exec` s profilem `comfy`).

## 3. Kontrakt API (video-stack `serve.py`)

Video nejde jako base64 v JSON: 32 MiB strop, třetina navíc za kódování a tělo
celé v paměti. Nahrává se zvlášť, syrově, pod otiskem obsahu. Stejný vzor má
appka u FINETUNE exportu (`PUT …/images/{sha256}`).

```
GET  /v1/video/scenes
       … + "drive": {"min_seconds": 2, "max_seconds": 10, "max_upload_mb": 90,
                     "minutes_base": 3, "minutes_per_5s": 3, "audio": true}
HEAD /v1/video/drives/<sha256>     200 | 404
PUT  /v1/video/drives/<sha256>     tělo = soubor videa, čte se proudem na disk
       201 {"id", "seconds", "fps", "width", "height", "audio": bool}
       409 otisk nesedí · 413 moc velké · 415 není video · 422 kratší než minimum
POST /v1/video/jobs
       {"drive": "<sha256>", "start": 1.5, "seconds": 8.0, "audio": true,
        "image": "<base64>", "seed": 42, "prompt": "volitelný popis"}
       202 {"job_id", "beats", "seconds", "minutes_est"} · 404 drive neexistuje
GET  /v1/video/jobs/<id>           beze změny; nová fáze "pose" před renderem
GET  /v1/video/jobs/<id>/result    beze změny (mp4, se zvukem, když byl chtěný)
```

- `scene`, `prompt` (bez `drive`) a `drive` se vylučují; `prompt` u `drive`
  je jen doplněk k promptu beatu.
- `drive` v katalogu je volitelný jako `custom`. Čísla jsou příklad; skutečná
  vzejdou z M0 (`minutes_*` z naměřených časů, `max_seconds` z toho, co engine
  udrží).
- `<sha256>` je 64 hex znaků, jinak 400 (jméno souboru vzniká z něj).
- Uložení `drives/<sha>.<přípona>` + `drives/<sha>.json` (výstup ffprobe).
  Úklid po 7 dnech od posledního použití; s tím se dodělá i dnešní TODO
  (`input/`, `output/`, `jobs/` po TTL).
- Limit 90 MB kvůli tunelu Cloudflare (strop těla 100 MB na běžném tarifu
  [I], ověřit skutečným nahráním). Zdrojové video nejvýš 120 s.
- Starší appka nový klíč v katalogu ignoruje, starší server ho nevrací:
  žádná verze se nerozbije.

## 4. Server: zpracování jobu

Fáze jobu: `pose` (ořez, kostra, fit) → `render` (beat n/m) → `assemble` →
`rife` → `audio` → `done`.

### 4.1 Ořez a normalizace (ffmpeg, bez GPU)

`-ss start -t seconds`, 16 fps, bez zvuku, rotace podle metadat (ffmpeg ji
aplikuje sám). Zvuk téhož úseku zvlášť do AAC. HDR z iPhonu (HLG, Dolby
Vision): pro odhad pózy stačí převod bez tónování; když detekce na HDR klipu
padá, přidat tone mapping (ověřit, že ffmpeg na SPARKu má `zscale`) [I].
Volání vždy seznamem argumentů, s timeoutem.

### 4.2 Kostra

`tools/drive.py pose` se rozdělí na funkci volatelnou z workeru a CLI obal.
Výstup jobu jde mimo repo: `drive/tmp/<job>_pose.webm` (do `.gitignore`),
v manifestu `"control": "tmp/<job>"`. `chain.py` skládá cestu z id a do
ComfyUI kopíruje podle basename, takže to projde beze změny [V čtením kódu,
I ověřit během]. Víc osob v záběru: bere se největší a nejvíc uprostřed přes
celý klip; první verze slibuje **jedno video = jedna osoba**.

Kontrola kvality kostry před renderem (levná, ušetří 10 minut GPU): podíl
snímků s detekovaným trupem. Pod prahem (návrh 70 % [I]) job skončí chybou
„Ve videu není dost dobře vidět postava“ místo renderu naslepo.

### 4.3 Manifest

Šablona `DRIVE_TPL` vedle `CUSTOM_TPL`: N control beatů nad jednou kostrou,
`transition: slices`, `crossfade` 6 jako tance, bez `photorealistic`
a bez oživení tváře. Počet beatů a délka posledního (4n+1) se počítají
z délky úseku; kostra se na konci doplní držením posledního snímku, aby žádný
beat nechtěl víc snímků, než kostra má. Rozlišení se dál počítá z poměru
stran **obrázku**, ne videa.

### 4.4 Fit kostry na postavu (nutné pro B, pro A jen když retarget nestačí)

1. Odhad pózy na zdrojovém obrázku (jeden snímek, stejný estimátor).
2. Kotvy: krk, střed boků, šířka ramen. Z řídicího klipu medián přes první
   vteřinu.
3. Měřítko = poměr délky trupu (krk → střed boků), posun srovná střed boků;
   u obrázku do pasu (boky nejsou vidět) se kotví krkem a šířkou ramen
   a nohy kostry vyjedou z rámu.
4. Kostra je kresba na černém pozadí, takže transformace je `scale` + `pad`
   / `crop` ve ffmpegu nad hotovým webm, nic se nepřekresluje.

Čistá funkce (kotvy → měřítko a posun) s testy bez GPU.

### 4.5 Engine A (když M0 rozhodne pro něj)

- Nové workflow `workflows/animate_14b_lightning_portrait.json` odvozené
  z ukázky v balíku preprocesu; ID nodů držet podle zvyklostí báze, ať
  `chain.py` dosazuje stejně jako jinde. Musí projít `validate.py`.
- Preproces jednou na job: `PoseAndFaceDetection` (s `retarget_image` =
  zdrojový obrázek) → `DrawViTPose` → uložit `pose` a `face` klip; okna
  renderu je čtou s `video_frame_offset` a `continue_motion`.
- V `chain.py` třetí hodnota `control_model: "animate"` vedle `fun` a `vace`.
- ONNX na CPU: změřit; když je preproces pomalý, zkusit tělo ze Sapiens2
  (torch, GPU) a obličejové výřezy z detektoru zvlášť.

### 4.6 Zvuk

Když `audio: true` a zdroj zvuk má, namuxuje se ořezaný zvuk do výsledku
(po RIFE, délka podle videa, `-shortest`). Tempo je 1,0×, takže sedí bez
úprav.

### 4.7 Testy a nasazení

- Bez GPU do CI (`.github/workflows/check.yml`): validace požadavku, plán
  beatů (délky 4n+1, doplnění kostry), fit, úklid po TTL, odmítnutí
  špatného otisku a přípony.
- Na SPARKu: `./validate.py --quiet`, jeden job od nahrání po mp4.
- Nasazení: `git pull` + restart user unity `video-api`. Nerestartovat, dokud
  běží `chain.py` nebo `story.py` (v září to skončilo OOM killem ComfyUI).
- README video-stacku: nová sekce ke kontraktu a k tomu, jaké video funguje.

## 5. Appka

### 5.1 Model a služba

- `VideoDriveSpec` (meze z katalogu) a `VideoCatalog.drive`, volitelné.
- `ImageStudioState.videoDrive`, app-scoped. Přenést na **všech** místech,
  kde se přenáší `videoCustom`, a rozšířit test přenosu (§1.1 past stavu).
- `VideoService.uploadDrive(File)`: SHA-256 proudem (`crypto`), `HEAD`,
  a když chybí, `PUT` proudem ze souboru (ne celé do paměti) s průběhem.
  `VideoService.animateDrive({image, driveId, start, seconds, audio, seed})`.
- Nová událost `GenUploading(sent, total)` [I], aby průběh nahrávání nešel
  přes `GenDownloading`.
- `GenNode`: `driveFileName` (kopie videa pod `GenImage.baseDir`, relativní
  jméno `<sha256>.<přípona>`, takže totéž video se neukládá dvakrát), `driveId`, `driveStart`, `driveSeconds`, `driveAudio`. Všechna
  volitelná, starý Hive záznam se načte beze změny. `isVideo: true`,
  `sceneId` null, `prompt` = „Podle videa“ nebo text uživatele.

### 5.2 Provider

`animateDrive(File video, {start, seconds, audio, prompt})`: zkopíruje video
k uzlu, založí uzel, nahraje, pošle job. Dál stávající `_runAsync`.

- **Retry:** pošle job se stejným `driveId`; na 404 nahraje znovu
  z `driveFileName` a zopakuje. Seed se drží jako u ostatních video uzlů.
- **Přerušení při nahrávání** (uspání appky): job ještě neexistuje, takže to
  není `GenInterrupted`, ale chyba uzlu s „Zkusit znovu“; server díky otisku
  nic neduplikuje. Po `GenSubmitted` platí dnešní obnova přes `follow`.
- **Úklid:** `deleteSession` dnes maže jen obrázky uzlů; masky, reference
  ani videa ne [V]. Řídicí video má desítky MB, takže se jeho mazání doplní
  (při smazání sezení; týž otisk sdílený víc uzly se maže až s posledním).

### 5.3 UI

- V `_AnimateSheet` třetí způsob zadání, řádek **„Podle videa“** s výběrem
  zdroje: Fotky (`image_picker.pickVideo`) a Soubory (`file_picker`).
  Tlačítko na dlaždici se ukáže i tehdy, když server nabízí jen `drive`.
- Po výběru obrazovka ořezu: náhled (`video_player`), začátek a délka
  v mezích z katalogu, přepínač „Zvuk z videa“, odhad „~N min“, tlačítko
  „Rozhýbat“. Krátká nápověda: jedna osoba, celá v záběru, klidná kamera.
- Video nad limit velikosti: hláška s velikostí a radou zkrátit ho ve
  Fotkách. Klientské překódování je až M3.
- Průběh na uzlu: „Nahrávám video 42 %“ → „Čtu pohyb…“ → „Beat n/m“ →
  „slepuji…“. Badge uzlu ve stromu odliší „podle videa“ od scény.
- Klávesnici schovat, žádný auto-focus (invariant). Texty česky natvrdo jako
  zbytek listu.

### 5.4 Testy a dokumentace

- Fixtures ze **skutečných** odpovědí serveru (`test/fixtures/`): katalog
  s `drive`, stav jobu ve fázi `pose`, odpověď na `PUT`.
- Testy: parsování katalogu s `drive` i bez něj; `GenNode` JSON tam a zpět
  a načtení starého záznamu; přenos `videoDrive` stavem; retry přes 404
  s falešným klientem; widget test listu (nabídka skrytá bez `drive`).
- `docs/video.md`: sekce „Podle videa“. `CLAUDE.md` beze změny (plány kryje
  `docs/plan-*.md`).
- Gate: `flutter analyze --no-fatal-infos`, `flutter test --exclude-tags screenshots`.

## 6. Co plán nedělá

- **Výměna postavy ve videu** (video zůstane, osoba se nahradí obrázkem;
  `background_video` + `character_mask`). Jiná funkce, jiný výstup.
- Víc osob, lip-sync na zvuk, klip delší než mez z katalogu.
- Klip nezačíná přesně obrázkem: první snímek už je v póze z videa. Náběh
  z obrázku je kandidát do M3, ne součást první verze.
- Lab: video kola lab neměří, nic se v něm nemění.

## 7. Milníky

| | repo | obsah | hotovo, když |
|---|---|---|---|
| **M0** | video-stack | sada, workflow pro A, fit pro B, měření, report, ukázky | `reports/phase6_drive.md` s čísly, Olin potvrdil engine |
| **M1** | video-stack | `drives`, job `drive`, fáze `pose`, zvuk, TTL, testy, README, nasazení | job z curl od nahrání po mp4 na SPARKu; CI zelené |
| **M2** | Ol1nLLM | §5 celé, `docs/video.md` | na iPhonu i Pixelu: vybrat video → klip ve stromu, retry i obnova po uspání |
| **M3** | obě | podle měření: klientské zkrácení a překódování, náběh z obrázku, víc snímků proti rozmazání, zrcadlení, delší mez | každá položka vlastní PR s číslem před a po |

M0 a M1 jsou PR ve video-stacku, M2 jeden PR tady. Po M2 build testerům
jako po každém milníku.

## 8. Akceptace první verze (po M2)

1. Osmivteřinový taneční klip z Fotek + celá postava z Image Studia → video,
   ve kterém postava z obrázku dělá tytéž pohyby ve stejném tempu, se zvukem
   z klipu. Čas do hotového videa nejvýš o třetinu nad odhadem v listu.
2. Obrázek do pasu + klip celé postavy: postava zůstane do pasu, záběr se
   neoddálí.
3. Anime obrázek projde stejně jako fotka (bez oživení tváře).
4. Video bez člověka skončí srozumitelnou chybou do dvou minut, ne po renderu.
5. Zavření appky během renderu: po návratu se video dotáhne. Zavření během
   nahrávání: uzel v chybě, „Zkusit znovu“ doběhne bez duplicit na serveru.
6. Server bez `drive` v katalogu: nabídka „Podle videa“ není vidět, zbytek
   listu funguje.

## 9. Rizika

| riziko | co s ním |
|---|---|
| Animate se na SPARK nevejde nebo je pomalý | M0 to změří dřív, než se staví API; záloha je B |
| ONNX preproces jen na CPU | měřit zvlášť; Sapiens2 na GPU jako náhrada těla |
| tvář malá → identita slabá (§1.3) | fit drží postavu velkou; nápověda v UI; čísla v reportu |
| rychlý pohyb se rozmazává | změřit na 1,0×; M3 víc snímků |
| velká videa z telefonu, pomalé nahrání | limit a hláška; M3 klientské překódování |
| broker úlohu odsune uprostřed renderu | jako dnes u Rozhýbat: `chain.py --resume`, job se dotáhne |
| noční režim, ComfyUI neběží | stávající hláška serveru, appka ji ukáže |
| cizí lidé ve videu | na serveru zůstává jen dočasně (TTL 7 dní), výstup nese postavu z obrázku |
| past přenosu stavu v provideru | test přenosu rozšířit dřív, než přibude pole |

## 10. Rozhodnutí vlastníka

Výchozí volba platí, dokud Olin neřekne jinak.

1. **Kde funkce je:** v listu „Rozhýbat“ jako třetí způsob (výchozí). Dlaždice
   už nese šest akcí a chip u promptu ovlivňuje generování obrázků, ne videa.
2. **Zvuk z videa:** ano, s přepínačem, výchozí zapnuto.
3. **Nejdelší klip v první verzi:** 10 s; definitivně podle časů z M0.
4. **Engine:** podle M0 (§2), potvrzení jedním slovem nad ukázkami.
