# lab

Dávkové experimenty nad ComfyUI: **co který model udělá s kterým promptem,
stylem a nastavením** — a co je přitom vlastně v grafu zapojené.

```bash
make lab          # webové UI na http://127.0.0.1:8765
make lab-check    # jen ověří prostředí (flutter, CF Access, fronta)
make lab-dry      # projede vše bez ComfyUI — na ověření nastavení, ne na výsledky
```

Nanečisto (`lab-dry`, nebo přepínač *režim* v UI) místo obrázků vyrábí
šrafované placeholdery. Je to způsob, jak ověřit, že dump, tabulka, panel
zapojení a metriky fungují, aniž by se sáhlo na GPU — ne způsob, jak něco
vygenerovat.

Workflow **staví kód appky** (`tools/lab/dump.dart` volá
`ComfyUIService.prepareForTest` → `_prepare`), takže lab měří to, co appka
opravdu posílá, ne napodobeninu, která se časem rozejde. Totéž platí pro
model bez grafu: `flux-schnell` dostane request z `FluxNimService.requestBody()`
(viz „Modely bez grafu“). Modely bere z `kImageModels` prořezaných podle
nainstalovaných checkpointů, styly z `kStylePresets`, pózy z `kPoseTemplates`
— nová položka v registru se v labu objeví sama.

## Jak to běží

```
plán → dump → prohlédnout → generovat
```

Dump je zadarmo (bez GPU, jeden boot `flutter test`) a vyrobí přesný seznam
buněk i jejich zapojení. Tabulka se vykreslí s placeholdery **dřív**, než se
sáhne na GPU — proto sweep nemůže překvapit. Ke každému modelu se navíc
dumpuje `__baseline` (týž prompt bez bloku stylu); bez něj nejde odlišit
„model na styl reaguje" od „tohle maluje pokaždé".

Výstup jde do `build/lab/<čas>/`: `wf/` (workflow + `manifest.json`), `img/`,
`thumb/`, `state.json`, `metrics.json`, `dump.log`. Generování je
**resumovatelné** — hotové buňky se přeskakují, takže restart serveru ani
zavření prohlížeče nic nestojí.

## Terminál

```bash
lab check                                   # flutter, CF Access, fronta ComfyUI
lab run --subject "a ballerina" --models juggernaut-xl,pony \
        --styles ukiyoe,baroque --flows txt2img,repose --ref foto.png
lab run --prompts-yaml candidates/prompts-example.yaml \
        --models pony,juggernaut-xl,flux-manga --flows txt2img --no-styles
lab run --ref-prompt "photo of a dancer" --sweep '__cn_apply__.strength=0.5|0.75|1.0'
lab run --ref foto.png --ref-tags --flows img2img --no-styles \
        --models illustrious-xl,pony --sweep 'param.editDenoise=0.5|0.65|0.8|0.9'
lab run --flows restyle --base-model flux-manga --models illustrious-xl \\
        --prompts-yaml pozice.csv --characters postavy.txt --styles vermeer
lab resume build/lab/20260826-0023          # dopočítat přerušený běh
lab score build/lab/20260826-0023
lab export build/lab/20260826-0023 --send   # do FINETUNE gallery
```

`lab resume` je totéž co tlačítko *Pokračovat* v UI: generuje jen buňky bez
obrázku a drží workflow, se kterými běh začal — znovu nedumpuje, takže
navázání po zabitém terminálu stojí jen to, co opravdu chybí. Stav se bere
z obrázků na disku, takže doplní i **selhané** buňky: restart ComfyUI uprostřed
běhu odepíše zbytek fronty během vteřin (HTTP 502) a běh skončí jako „hotovo“
s chybami — UI pak nabídne *Doplnit selhané*.

`lab` není nainstalovaný příkaz; z kořene repa jde přes make, jinak
`cd tools/lab && go run . <příkaz>`. `resume` a `score` berou id běhu,
cestu, nebo nic (= poslední běh):

```bash
make lab-resume                          # poslední běh
make lab-resume RUN=20260914-200437      # konkrétní běh podle id
make lab-score RUN=20260914-200437
```

Neposílej `resume` na běh, který ještě jede v jiném terminálu nebo v UI — buňky
by se renderovaly dvakrát.

## Prompty po rodinách (`--prompts-yaml`)

Jeden námět, tři jazyky. Tagový checkpoint, fotoreal SDXL a FLUX chtějí týž
obrázek popsaný jinak, takže jediné textové pole nutí buď psát tagy i pro FLUX,
nebo pouštět každou rodinu jako vlastní běh — a pak se výsledky nedají položit
vedle sebe pod jedním seedem. Soubor to řeší:

```yaml
portrait:
  danbooru: "1girl, solo, looking at viewer, upper body"
  juggernaut: "a portrait of a young woman, looking at the camera"
  flux: "A portrait photograph of a young woman looking at the camera."
street-night:
  danbooru: "1boy, city, night, rain, neon lights"
  juggernaut: "a man on a city street at night in the rain"
  flux: "A photograph of a man on a city street at night in the rain."
```

```bash
lab run --prompts-yaml candidates/prompts-example.yaml \
        --models pony,juggernaut-xl,flux-manga --flows txt2img --no-styles
```

V UI je to políčko pod textovým polem promptů; soubor se čte hned při nahrání,
takže překlep je vidět, dokud ho máš na obrazovce.

**Rodinu vybírá model, ne soubor.** Bere se z registru appky:
`promptDialect: booru` ⇒ `danbooru` (Pony, Illustrious, NoobAI, WAI, Hassaku,
Animagine, AtomixPony, AutismMix), zbytek dělí architektura — dedikovaný graf
nebo gen-queue ⇒ `flux` (FLUX manga, Schnell, Kontext, Fill), generická SDXL
šablona ⇒ `juggernaut` (Juggernaut XL i Lightning, CyberRealistic, RealVis,
Lustify, SDXL base, SD 1.5). Nový model se tím zařadí sám a `promptFamily`
na modelu v manifestu říká kam.

**Textové pole se pak chová jako prefix** a osa je součin: dva řádky × tři
prompty ze souboru = šest sloupců na model (`masterpiece · portrait`, …).
S prázdným polem je prefix prázdný a jedou jen prompty ze souboru.

**Chybějící rodina běh zastaví**, nespadne na náhradní text: fráze poslaná
tagovému checkpointu vyrobí obrázek, který vypadá jako měření toho promptu
a není jím. Odhad to řekne dřív, než se něco spustí (*„portrait nemá text pro
danbooru (Pony V6)"*), dump je pojistka. Totéž platí pro překlep v názvu
rodiny — ten by jinak text tiše zahodil, takže ho parser odmítne i s číslem
řádku.

Osa promptů zůstává jednorozměrná: `manifest.prompts` nese **popisky** sloupců
(text se liší model od modelu, takže jeden být nemůže), buňka nese `promptBody`
a v `prompt` text přečtený zpátky z grafu — tedy ten, co se opravdu poslal.

## Tagy z předlohy (`--ref-tags`)

V UI zaškrtávátko „tagy z předlohy (WD14) jako prompt“ pod referencí. Z
předlohy se přečtou booru tagy a připojí se **za** každý řádek promptu
(vlastní text první, jako styl v appce); s prázdným polem jsou promptem samy.
Účel: img2img z fotky na booru modelu (Illustrious, Pony, NoobAI…) bez psaní —
tagový model prózu čte špatně a bez promptu nemá k čemu fotku přitáhnout.

- **Tagger** je `wd14.py`, zrcadlo sidecaru FINETUNE gallery
  (`finetune-gallery/tagger/main.py`): týž `wd-swinv2-tagger-v3`, preprocess
  i prahy (0.35 obecné, 0.75 postavy), tedy stejné tagy, jaké galerie dá
  obrázku jako `auto` caption. Běží lokálně na CPU (~3 s), protože sidecar je
  na SPARKu jen v LAN bez Cloudflare. Nastavení jednou: `make lab-wd14`
  (venv labu + model ~450 MB z Hugging Face do `~/.cache/lab-wd14`).
- **Pořadí**: tagy postav, pak obecné podle jistoty; quality prefix modelu
  (`score_9…`, `masterpiece…`) předřadí builder jako vždy. Rating tagy do
  promptu nejdou.
- **Vynechané tagy** (`refTagDrop` v `reftags.go`): ty, které popisují
  předlohu *jako fotku*, ne co na ní je — `realistic`, `photorealistic`,
  `photo (medium)`, `cosplay`, `blurry…`, `depth of field`, `film grain`,
  vodoznaky a podpisy. Na booru modelu by táhly zpátky k fotce nebo by se
  dokreslily. UI je vypíše pod náhledem tagů.
- Běh si tagy uloží do `ref-tags.json` (co tagger viděl, co šlo do promptu,
  co vypadlo) a do `prompts.txt`; `spec.json` je nemá, takže se při novém
  běhu přečtou znovu. Chybějící venv nebo pád taggeru běh **zastaví** před
  dumpem — buňky bez tagů by nesly popisek promptu, který nikdo neposlal.
- U fotoreal modelů (Juggernaut) a FLUXu tagy fungují hůř než věta; flag je
  stavěný na booru modely.

## Pozice → restyle (flow `restyle`)

Dva modely na jeden obrázek: **model pozice** nakreslí z textu fotku, **model
restylu** ji přemaluje do stylu. Každý umí půlku — FLUX nebo Juggernaut znají
reálné věci a pózy, ale styly dělají slabě; Illustrious zná stovky stylů, ale
složitější námět nenakreslí. Předávání obrázků mezi kroky dělá lab sám.

```bash
lab run --flows restyle --base-model flux-manga --models illustrious-xl \
        --prompts-yaml pozice.csv --characters postavy.txt \
        --styles vermeer,ukiyoe
```

V UI je to blok „pozice → restyle“: vybráním modelu pozice se flow přepne na
`restyle`, modely zaškrtnuté v seznamu jsou ty, které přemalovávají.

**Qwen-Image jako model pozice** (`--base-model qwen-image`): jednoprůchodová
náhrada za FLUX v prvním kroku, licence Apache 2.0 (FLUX.1-dev je
nekomerční). Graf `assets/comfyui/qwen_image_txt2img.api.json` je
referenční nastavení ComfyUI: `qwen_image_fp8_e4m3fn` + Qwen2.5-VL 7B fp8
(typ `qwen_image`), AuraFlow shift 3.1, 1328², 20 kroků, cfg 2.5. Na SPARKu
(2026-11-10, vedle běžícího labu s Illustrious) **131–167 s na obrázek**,
na L40S 20–35 s; restyl Illustrious nad fotkou pak 34 s. Volná paměť SPARKu
klesla se Qwen + Illustrious v ComfyUI ze 47 na 31 GiB, profil `comfy`
ho tedy unese. Fotka se dělá jednou na pozici × postavu, takže u běhu
s desítkami stylů na fotku je to malá část času. Čte větu, tedy sloupec `flux`, ale na rozdíl od FLUXu
**čte i negativ** (cfg 2.5), takže negativ běhu i sloupec `negative` u něj
platí. Je v registru appky (`kImageModels`, jen txt2img) a lab ho bere
odtamtud; nabízí se, jen když ComfyUI hlásí jeho váhy v `UNETLoader` (seznam vah
neznámý = ukáže se). Jako model restylu se přeskočí (ControlNet v grafu
nemá) a styly umí hůř než Illustrious.

**Prompt má tři vrstvy** a každý krok dostane jen ty, které mu patří:

| vrstva | odkud | 1. krok (pozice) | 2. krok (restyle) |
|---|---|---|---|
| pozice | `--prompts-yaml` (YAML nebo CSV), text podle rodiny modelu | ano | ano, v textu pro *svou* rodinu |
| postava (vlasy, oči, etnikum) | `--characters`, jeden řádek = jedna postava | ano | ano |
| styl (epocha, malíř, materiál) | `--styles` / `--styles-file`, dialekt podle modelu | ne | ano, **vpředu** (za quality prefixem) |

Fotka pozice se dělá **jednou na dvojici pozice × postava** a každý další
styl, model restylu nebo hodnota sweepu je jen druhý krok nad stejnou fotkou.
Dvě pozice × dvě postavy × pět stylů × dva modely restylu = 4 fotky a 40
restylů (+ baseline bez stylu ke každému modelu).

**Styl jde v restylu dopředu** (`param.stylePosition=front` jako výchozí
ve flow `restyle` i `repose`, stejně jako appka v „Zachovej pózu“; ostatní
flow zůstávají na `end` jako appka jinde). Prompt restylu nese i pozici a postavu,
často 150–200 tokenů s váženými tagy, a styl na konci padne do posledního
77tokenového bloku CLIPu s nejmenší vahou — obrázky pak vycházely skoro
stejné. Změřeno na Illustrious nad fotkou z Hassaku (2026-11-10): `front`
pohnul obrázkem 2–4× víc než `end` (průměrná vzdálenost od baseline 39–60
proti 12–20) a póza z hloubkové mapy zůstala. Appkové pořadí jde vrátit
overridem nebo sweepem `param.stylePosition=end`. Pravidlo je jedno pro
appku i lab (`kRestyleStyleInFront`).

**Restyl z fotky** (L40S, 2026-11-11, dva běhy, seed 777, SFW pozice; čísla
jsou průměrná reakce vůči baseline, tedy barva — rozhodl pohled na archy):

- **Model pozice**: z fotoreálné fotky se styl přenáší silněji než z anime
  obrázku — Juggernaut 0,64–0,79 proti Hassaku 0,38–0,67 u týchž restylerů.
  Lustify, CyberRealistic a RealVis drží dvojici i pózu na všech buňkách
  (3 scény páru × 6 restylerů × 7 stylů) a mezi sebou se liší míň než
  restylery.
- **Restyler**: NoobAI 0,61, Illustrious 0,60, AutismMix a Pony 0,52, SDXL
  base 0,50, Hassaku 0,46. Baroko na Illustrious jen ztmaví (vysoké číslo
  je tma, ne styl). SDXL base maluje olej a linoryt nejvěrněji, ale mění
  tváře. Juggernaut jako restyler drží fotku (0,35–0,48): jeho prompt nese
  `photorealistic` ze sloupce pozice.
- **Prefix kvality**: na NoobAI tlumí styl o 0,12, na Illustrious nad anime
  fotkou o 0,08. Pony a AutismMix bez score tagů vyblednou do sépie — score
  tagy jsou jejich ovladač kvality. Proto `ImageModelSpec.restyleQualityPrefix`
  (false jen u NoobAI a Illustrious) a výchozí `param.qualityPrefix` ve flow
  `restyle`/`repose` podle něj — appka i lab volají tutéž funkci
  `restyleKeepsPrefix()`. **Baseline restylu jede se stejným prefixem jako
  stylované buňky**, tedy u NoobAI a Illustrious bez něj: reakce se měří
  proti baseline a ta se smí lišit jen blokem stylu. Prázdný námět styl
  nepošle (`styleApplies()`), a prefix pak zůstává.
- **Dialekt**: booru tagy přenášejí styl silněji než věta (NoobAI +0,11 až
  +0,16) — to už výchozí dialekt podle modelu dělá.

Doporučené nastavení: model pozice Lustify / CyberRealistic / RealVis, restyl
NoobAI nebo Illustrious, zbytek výchozí. Verdikt ke každému modelu je ve dvou
polích podle role: `ImageModelSpec.restyleNote` (restyler — UI labu pod čipem
modelu, appka v pickeru v režimu „Zachovej pózu“) a `positionNote` (model
pozice — jen lab, pod čipem a v nápovědě u modelu pozice; appka tu roli nemá).
Nápověda skládá doporučení z registru, ne z natvrdo psaných jmen.

Na uzlu appky se pořadí neukládá: repose uzel z verze před 1.39 má styl na
konci promptu, novější vpředu — rozliší je `GenNode.createdAt`. „Prefix
vynechán“ je na uzlu `positivePrefix: null`, stejně jako u modelu bez
prefixu; galerie při re-exportu takový null zatím nepřepíše (FineTuneGallery,
`COALESCE` v ingestu) — oprava patří tam.

`txt2img` s `POSE_MODE=depth` staví stejný graf jako `repose`, ale prompt
skládá jako txt2img (styl na konci, prefix podle presetu): appka tuhle
kombinaci neposílá, tak lab nemá co napodobit. Rozdíl mezi takovými sloupci
je tedy flow i pořadí v promptu.

Pozice jako tabulka — sloupec `pony` je rodina `danbooru`, oddělovač může být
čárka, středník i tabulátor (český Excel), BOM nevadí:

```csv
id,juggernaut,pony,flux,negative
standing,"a woman standing, full body","1girl, solo, standing, full body","A photograph of a woman standing, full body.","sitting, chair"
sitting,"a woman sitting on a chair","1girl, solo, sitting, chair","A photograph of a woman sitting on a chair.",
```

**Negativ pozice** (sloupec `negative`, v YAML klíč `negative:` vedle rodin)
je volitelný a říká, co na téhle jedné pozici být nemá. Je jeden pro všechny
rodiny a s negativem běhu (`--negative`, pole „negativ“) se **sčítá**:

```
negativ modelu (preset)  +  negativ běhu  +  negativ pozice
```

spojené čárkou v tomhle pořadí; tag, který je v negativu běhu i pozice, jde
jednou. Platí v obou krocích — fotka pozice i každý její restyle — protože
co na pozici nepatří, nepatří ani na přemalbu. Prázdná buňka = pozice jede jen
s negativem běhu. **Čte ho jen generická SDXL šablona**: `flux-manga` (cfg 1)
a `flux-schnell` negativní podmínění nemají, takže u nich se neuplatní žádný
z těch tří a odhad to před startem řekne jmenovitě. Co do buňky opravdu šlo,
je v manifestu jako `negative` (čtené zpátky z grafu).

Postavy jsou obyčejný text, řádek na postavu (`long red hair, green eyes,
pale skin`), a **jdou všem rodinám stejně** — jsou to krátké výčty, které čte
tagový model i FLUX. U věty pro FLUX se postava připojí za čárku místo tečky.

**Předání fotky.** Buňka restylu nese v manifestu `dependsOn` (id buňky
pozice) a `hintImage` (zástupné jméno v grafu). Runner jede **fotku po fotce**: nakreslí
fotku pozice, nahraje ji do ComfyUI, přepíše zástupné jméno v `LoadImage`
a hned pustí všechny její restyly; teprve pak další fotku. Výsledky tak
přibývají po celých řádcích a přerušený běh má hotové pozice kompletní.
Cena: modely se střídají u každé fotky — zadarmo, dokud je ComfyUI udrží
v paměti všechny, jinak je to nahrání checkpointu na každé přepnutí. Pak
pomůže `LAB_STAGE_ORDER=photos-first` (nejdřív všechny fotky, potom restyly
model po modelu). Když se fotka nevygeneruje, závislé buňky selžou
s důvodem („fotka pozice … se nevygenerovala“) a `lab resume` je doplní.
V tabulce jde fotka pozice **hned nad své restyly** (řazení „prompt → styly
pod sebou“, u dvoufázového běhu výchozí, dokud si řazení nevybereš sám) a její
náhled je v hlavičce každého řádku restylu. Při řazení podle stylu fotka
„svůj“ řádek nemá, takže pás fotek zůstává vcelku a je až za restyly — dřív
byl první a u tisíců pozic zabral celé první strany, kde byla hotová jediná
fotka.

**Čím restyle fotku drží** (`--hint`, v UI „čím restyle drží fotku“, osa sweepu
`param.hint=depth|canny`):

- `depth` (výchozí) — hloubková mapa, stejný graf jako „zachovej pózu“
  v appce (txt2img šablona, denoise 1.0, síla 0.75 / konec 0.9 u SDXL, 0.55
  u FLUXu). Drží objem a postoj.
- `canny` — hrany (`Canny` 0.4 / 0.8) přes tentýž SDXL union ControlNet
  s typem `canny/lineart/anime_lineart/mlsd`. Drží siluetu a nechá model
  měnit povrch; stojí na hranách, takže hladký předmět s málo hranami se
  rozpadne a členitý drží. Appka tuhle cestu neposílá — je to jen laboratorní
  volba (`StructureHint` v `comfyui_service.dart`, výchozí `depth`).

Co se přeskočí (vždy s důvodem v tabulce, odhad na to upozorní předem):

- model restylu bez ControlNetu (`sd15`),
- FLUX jako model restylu s `canny` — jeho hint síť je jen hloubková,
- gen-queue modely (`flux-schnell`) ve druhém kroku — nemají graf, do
  kterého by šlo fotku zapojit.

Odhad počtu buněk tyhle přeskočené počítá, takže může vyjít vyšší než běh.

**FLUX.1-dev je v registru `flux-manga`**: jeho txt2img graf je `UNETLoader
flux1-dev` bez LoRA.
`canny` cesta je ověřená jen nanečisto (tvar grafu); že server má uzel
`Canny` a union typ, ukáže až první ostrý běh.

Do FINETUNE gallery jde restyle jako potomek své fotky pozice, takže strom
v galerii odpovídá tomu, z čeho obrázek vznikl.

## Kandidáti stylů

Styly, které ještě nejsou v `kStylePresets`, se ověřují ze souboru:

```bash
lab run --subject "a ballerina" --models juggernaut-xl,pony --flows repose \
        --ref foto.png --styles-file candidates/artists.json \
        --styles monet,impressionist
```

Soubor je pole `{id, label, block, …}`; čte se i `artist` a `period`.
Ostatní klíče se tolerují — kandidátský soubor je pracovní dokument a pole
mu přibývají dřív než appce. Chybějící `id` nebo `block` je chyba už
v odhadu, ne až v dumpu.

`--styles` soubor zužuje a **id, které v souboru není, se vezme z registru**.
Kandidát tak stojí ve stejné tabulce, pod stejným seedem a předlohou, jako
existující styl, se kterým by mohl být duplicitní (`monet` × `impressionist`),
nebo jako nejslabší styl registru, který určuje laťku reakce. Id, které není
nikde, shodí dump dřív, než se sáhne na GPU.

Kandidát může mít i `booru` — tentýž styl v danbooru tazích. Dostanou ho
modely s `promptDialect: booru` (Pony, Illustrious, anime SDXL), ostatní
`block`; bez `booru` jde `block` všem. Každá buňka manifestu proto nese
`styleText` — text stylu, který model opravdu dostal — a v parametrech
`styleDialect`. Ukazuje je tooltip buňky a zásuvka.

`candidates/cultural-booru.json` doplňuje booru text 39 kulturním stylům, které
ho v registru nemají (s bloky převzatými z registru, takže `natural` pošle
přesně to, co appka). Tagy jsou návrh k měření; co by měnilo obsah místo stylu
(vousy, roucha, tygr, „x-ray“, anatomie), je vynechané a popsané v `note`.

Osa `param.styleDialect=natural|booru` pošle všem modelům tentýž dialekt bez
ohledu na jejich vlastní. Tak jde srovnání tagů s frázemi zopakovat bez ručně
psaných variant id (viz ablace třetí vlny v `docs/style-matrix.md`).

## Účesy (flow `hair`)

Kadeřník v appce (dlaždice → nůžky) je inpaint s maskou, kterou nikdo
nekreslí: face parsing na serveru najde vlasy a tvář, `lib/models/hair_mask.dart`
z nich postaví masku podle tvaru účesu. Lab to rozděluje na dva kroky, protože
dump běží bez sítě:

```bash
lab hairmasks --ref portret.png                 # analýza + masky pro všechny tvary
lab run --flows hair --ref portret.png --hair-masks build/lab/hairmasks/portret \
        --models flux-fill,juggernaut-xl --hairstyles pixie,wolf-cut,m-buzz \
        --subject "-"
```

`hairmasks` nahraje referenci, pustí `assets/comfyui/hair_analyse.api.json`,
stáhne čtyři masky (výstupy páruje podle prefixu jména, ne podle pořadí), přes
`tools/lab/hairmask.dart` postaví masku pro každý **tvar** z kandidátů
(`candidates/hairstyles.json`, kopie z MangaPrompts bench) a nahraje je na
server. Odmítnutý tvar (bez tváře, málo vlasů) se zapíše do `masks.json` a dump
jeho buňky přeskočí s důvodem. Buňka = model s `inpaint` × účes × varianta;
styly ani prompty se nenásobí (`--subject` je jen formalita CLI). Graf staví
`ComfyUIService.prepareHairInpaint`, tedy totéž, co pošle appka.

Z hodnocení účesů lab spočítá jen identitu (metrika *tvář*, stejná stupnice
jako bench); délku, ofinu a CLIP rozpoznání dělá
`MangaPrompts/tgbot/tools/bench/score.py` na SPARKu,
výsledky jsou v `MangaPrompts/docs/hair-matrix.md`. Webové UI flow `hair`
nenabízí, jen terminál.

## Sweep a override

Jedna osa na běh. Cíl se míří **na uzel**, ne na jakýkoli vstup daného jména:

| tvar | význam |
|---|---|
| `__cn_apply__.strength` | syntetický uzel vložený appkou |
| `#5.steps` | id uzlu ze šablony |
| `KSampler.cfg` | všechny uzly té třídy |
| `param.editDenoise` | skutečný parametr `_prepare` (znovu volá builder) |
| `?<cíl>` | nulová shoda tolerována |

**Cíl bez jediné shody je chyba.** Sweep síly ControlNetu nad flow, kde žádný
ControlNet není, je nesmyslný běh a má spadnout před GPU. Když cíl chybí jen
u některých modelů (flux-manga mimo repose nemá `__cn_apply__`), přeskočí se
ty buňky a důvod je vidět v tabulce.

Rozdíl, na kterém záleží: `steps/cfg/sampler/scheduler/rozměry` **přebíjejí
preset modelu** — sweep je nastaví všem stejně, takže rozbije kalibraci
(juggernaut-lightning má 6 kroků schválně) a výsledek pak není verdikt
o modelu; takové buňky mají v tabulce odznak. Naproti tomu
`editDenoise/seed/latent/pose` jsou parametry flow a chovají se jako v appce.

**`KSampler` má i flux-manga.** Jeho šablony (`flux_manga_*.api.json`) mají
sampler zapečený (cfg 1.0, euler/simple, 20 kroků txt2img, 28 img2img) a
`_prepare` ho nepatchuje, protože `ckptName == null`. Sweep `KSampler.cfg`
nebo `.steps` ho ale **zasáhne** — ověřeno nanečisto, uzel `18`, 0 přeskočených
buněk. FLUX je distilovaný na cfg 1: vyšší hodnota zdvojí čas a obraz zhorší.
Odhad běhu na to varuje jen u sweepu nebo overridu `KSampler.*` („sampler
zapečený v šabloně … přepíše“); jiné cíle (seed, LoRA) flux-manga dostane jako
každý jiný model.

### Modely: architektura a jazyk promptu jsou dvě osy

ComfyUI modely, prořezané podle checkpointů na serveru, plus `flux-schnell`
přes gen-queue (viz „Modely bez grafu“ níž). `flux-kontext` zatím ne.

| skupina | modely | jazyk promptu (`promptDialect`) |
|---|---|---|
| SDXL, fotoreal | `juggernaut-xl`, `juggernaut-xl-lightning` | věta (`natural`) |
| SDXL, anime | `pony`, `atomix-pony-anime`, `illustrious-xl`, `noobai-xl`, `wai-illustrious`, `animagine-xl` | booru tagy |
| FLUX | `flux-manga` (txt2img, img2img, repose), `flux-fill` (jen inpaint) | věta |
| SD 1.5 | `sd15` (bez ControlNetu, bez pózy) | věta |
| gen-queue (NIM) | `flux-schnell` (jen txt2img, bez grafu) | věta |

### Modely bez grafu (gen-queue / NIM)

`flux-schnell` neběží přes ComfyUI, ale přes gen-queue
(`llm.ol1n.com/nim/flux-schnell`, `FLUX_NIM_URL`). Místo grafu se do
`wf/<id>.json` zapíše **request body** — a staví ho appka sama,
`FluxNimService.requestBody()`, takže lab ani tady neměří kopii.

Co z toho plyne pro plán:

- **jen `txt2img`** — img2img umí `flux-kontext`, a ten by potřeboval dostat
  referenci dovnitř requestu; zatím není v nabídce,
- **1024×1024 a 4 kroky napevno** — appka je nenabízí, takže je nenabízí ani
  lab. `LATENT` buňku odmítne, ne přebije,
- **žádná LoRA, póza, tvář ani `KSampler.*`** — to všechno jsou uzly grafu.
  Buňka se **přeskočí s důvodem**, nevznikne obrázek, který by vypadal jako
  měření té páčky. `?cíl.vstup=…` (nepovinný override) mixovaný plán pustí,
  sweep na uzel ne: jeho varianty by byly identické buňky pod různými štítky,
- **žádný negativ** — Schnell nemá negativní podmínění, takže manifest u
  buňky píše `negative: null`; `NEGATIVE` se do requestu nedostane,
- **batch se ignoruje** — jeden request je jeden obrázek (appka posílá n
  requestů za sebou). Manifest zapíše `batch: 1`, i když se žádalo víc.

Zbývají tedy osy **prompt, styl, seed** a laboratorní
`param.stylePosition` / `param.qualityPrefix` / `param.styleDialect`.
Schnell nemá `positivePrefix`, takže `qualityPrefix` buňku nezmění a `front`
je totéž co `first` (jako u Juggernautu a fluxu) — `end` se od nich ale liší
pořád. To je málo os, ale je to
přesně ta otázka, kvůli které to vzniklo: `docs/style-matrix.md` flux-schnell
nikdy neměřil, takže jeho `styleNote` v registru je jediný, pod kterým žádný
verdikt není.

**Architektura** (SDXL / FLUX / SD 1.5) rozhoduje, co se do grafu dá zapojit:
LoRA (`loraFamily`, viz níž), ControlNety, metodu tváře. **Jazyk** rozhoduje,
jak se píše prompt a který text stylu se pošle. Všechny booru modely jsou SDXL,
ale ne každý SDXL je booru — Juggernaut čte věty a tagy mu nepomáhají. Obě osy
se nekryjí ani u LoRA: `animagine-xl` má LoRA rodinu `sdxl` jako Juggernaut,
a přitom čte tagy.

### Nabídka „sweep — jedna osa“ v UI

| volba | cíl | výchozí hodnota | koho zasáhne |
|---|---|---|---|
| síla ControlNetu | `__cn_apply__.strength` | šablona pózy 1.0, auto hloubka 0.7, repose 0.75, repose flux 0.55 (odhad) | SDXL se šablonou pózy, SDXL img2img bez šablony (auto hloubka), repose a `POSE_MODE=depth`; flux-manga jen v repose. `sd15` nikdy |
| konec ControlNetu | `__cn_apply__.end_percent` | 1.0, repose 0.9 | jako řádek výš |
| síla úpravy | `param.editDenoise` | jako appka (`effectiveEditDenoise`): se stylem 0.9, baseline preset `img2imgDenoise` (~0.72) | jen **img2img** u generické šablony (SDXL + `sd15`). Šablona pózy ji přebije (0.9), inpaint jede na 1.0, flux-manga má denoise zapečený. V txt2img a repose se builderu vůbec nepředá — buňky vzniknou, ale jsou totožné |
| cfg ⚠ | `KSampler.cfg` | preset (SDXL 5–6.5, Lightning 2.0, flux 1.0) | **všechny** modely s grafem včetně flux-manga (viz výš); `flux-schnell` se přeskočí |
| kroky ⚠ | `KSampler.steps` | preset (SDXL 28–30, Lightning 6, flux 20/28) | všechny s grafem; `flux-schnell` má 4 kroky napevno a přeskočí se |
| seed | `param.seed` | 777 | všechny, `flux-schnell` taky; na odhad, jestli je rozdíl styl, nebo šum |
| LoRA | `param.lora` | — (`none` = bez LoRA) | kombinace z jiné architektury (`loraFit` incompatible) se přeskočí už v plánu, stejně jako `flux-schnell` (nemá graf) |
| síla LoRA | `param.loraStrength` | `kDefaultLoraStrength` 0.9, rozsah −1…2 | jen s vybranou LoRA |
| síla tváře — embedding | `__face_apply__.ip_weight` | 0.6 (odhad, ne měření) | **jen SDXL**, metoda `instantid`/`both`, a jen kde je odkud číst tvář (níž) |
| síla tváře — klíčové body | `__face_apply__.cn_strength` | 0.8 | jako řádek výš |
| síla tváře (PuLID) | `__face_apply__.weight` | 0.9 | **jen flux-manga** se zapnutou tváří v repose |
| metoda tváře | `param.faceIdentity` | `none` | SDXL: tři různé mechanismy; flux: každá hodnota je PuLID (manifest píše, co doopravdy běželo) |
| text stylu | `param.styleDialect` | jazyk modelu | jen s vybraným stylem; rozdíl dává jen styl s `booru` textem (umělci), kulturní styly posílají obě hodnoty stejně |
| síla dotažení tváře | `__face_detail__.denoise` | 0.4 | jen se zapnutou identitou **a** dotažením; SDXL i flux |
| pozice stylu | `param.stylePosition` | `end` (appka), ve flow `restyle` a `repose` `front` (appka v „Zachovej pózu“) | jen s vybraným stylem: `end` = prefix, námět, styl; `front` = prefix, styl, námět; `first` = styl, prefix, námět. Bez prefixu (Juggernaut, flux, `qualityPrefix=off` nebo restyl na NoobAI a Illustrious) je `first` totéž co `front` — taková buňka se přeskočí s důvodem |
| kvalitativní prefix | `param.qualityPrefix` | `on` (appka); restyle/repose se stylem `off` u NoobAI a Illustrious | modely s `positivePrefix`: anime SDXL (`masterpiece, best quality…`, u NoobAI `very awa`) a pony score tagy. Juggernaut a flux žádný nemají, buňky vyjdou stejné |
| čím se drží fotka pozice | `param.hint` | `depth` | jen flow `restyle`: `depth` nebo `canny`; FLUX jako model restylu má jen `depth`, buňky s `canny` se přeskočí |

Pozice stylu a prefix jsou laboratorní osy, jejich výchozí hodnoty jsou
appka: `prefix, námět, styl` všude kromě „Zachovej pózu“, kde jde styl
dopředu a prefix podle `restyleKeepsPrefix()` (`applyStylePreset`,
`_prepare`). Existují kvůli otázce,
proč anime modely styl nepřevezmou: CLIP váží dřívější tokeny víc a tagy
estetického hodnocení v prefixu jdou první. Skládání je v
`composeCellPrompt()` (`dump_spec.dart`), builder dostane `positivePrefix:
false`, když prefix píše buňka sama (`first`) nebo je vypnutý. Hodnoty jdou
i jako override pro celý běh: `--override 'param.qualityPrefix=off'`
a sweep pozice vedle toho. Manifest je u buňky nese v `params`, prompt
v tabulce je čtený zpátky z grafu.

„Odkud číst tvář“ = uzel `__depth_src__`: repose, `POSE_MODE=depth`, nebo SDXL
img2img bez šablony pózy (auto hloubka). Šablona kostry fotka není — tvářové
cíle tam nemají uzel a buňky se přeskočí. Síla FaceID
(`__faceid_apply__.weight`, 0.8) v nabídce není; z terminálu jde
`--sweep '__faceid_apply__.weight=0.6|0.8|1.0'`, stejně jako tvary `#id.vstup`
a `?cíl`.

## LoRA a trigger words

Nabídka LoRA v ovládacím panelu je **živá ze serveru**
(`/object_info/LoraLoader`) a není abecední — řadí se podle toho, jak která
sedí na vybrané modely, podle registru appky
(`lib/models/lora_family.dart`). Bez vybraného modelu se řadí podle linie.

Za jménem jsou v závorce **trigger words** — slova, na která soubor reaguje.
Nejsou hádaná z názvu; čtou se z hlavičky samotného `.safetensors` přes
`GET /view_metadata/loras`, ve třech úrovních důvěry:

| zdroj | co to je |
|---|---|
| `metadata` | výslovné pole s triggerem (`avatar_trigger`) |
| `tagy` | popisky, které měl **každý** trénovací obrázek (`ss_tag_frequency`, pokrytí ≥ 99 %) |
| `dataset` | názvy trénovacích složek, když soubor popisky nemá (`7_hoodie` → `hoodie`) |

Booru boilerplate (`1girl`, `solo`, `looking at viewer`) vypadává, i když
pokrývá celý dataset — napsat ho zpátky nic neudělá. Složka pod 8 obrázků
nemluví vůbec. Z 36 LoRA na serveru takhle vyjde trigger u 19 (17× z tagů,
1× z výslovného pole, 1× z názvu složky); zbytek hlavičku buď nemá, nebo v ní
není nic použitelného — a lab to řekne, místo aby si vymýšlel.
Vyčtená metadata se cachují v `build/lab/lora-triggers.json` — hlavička daného
souboru se nemění, takže se čtou jednou za život.

Tlačítko *vložit do promptů* předsadí triggery na začátek každého řádku
promptu (dřívější tokeny mají větší CLIP váhu — stejný důvod, proč appka
řetězí prompty odpředu).

Sílu bere lab z appky (`kDefaultLoraStrength`), rozsah je −1…2: záporná
hodnota koncept **odtlačuje**, proto má posuvník značku na nule.

LoRA je i osa sweepu:

```bash
lab run --subject "a ballerina" --models illustrious-xl \
        --sweep 'param.lora=none|style-usnr-thin-paint.safetensors'
lab run --subject "a ballerina" --lora style-usnr-thin-paint.safetensors \
        --sweep 'param.loraStrength=0|0.5|0.9|1.4'
```

`none` je hodnota jako každá jiná — dá buňku bez LoRA, tedy srovnávací
baseline uvnitř téhož sweepu.

Buňky, kde LoRA na model architekturou nesedne, se **přeskočí s důvodem**
(SD 1.5 LoRA na SDXL není no-op: UNet klíče nesedí, ale sdílený CLIP-L ano,
takže jen rozhodí prompt). Odhad to řekne dřív, než se pustí GPU — a když
nesedne na *žádný* vybraný model, je to blocker.

## Řazení tabulky

Sloupce jsou vždycky modely (omezená osa). Uvnitř flow se dá přepnout, co je
nadřazené:

- **styl → prompty pod sebou** (výchozí) — jeden styl, pod ním všechny prompty.
  Odpovídá otázce „drží ten styl napříč náměty?"
- **prompt → styly pod sebou** — jeden námět, pod ním všechny styly. Odpovídá
  otázce „co ten model udělá s mým promptem v různých stylech?"

Volba se pamatuje v prohlížeči.

## Odeslání do FINETUNE gallery

Hotový běh jde poslat do galerie na NAS (`finetune.ol1n.com`) — tam se výstupy
hodnotí a staví z nich LoRA datasety. Stejný protokol, jaký používá appka na
session (`lib/services/finetune_export_service.dart`), takže běh z labu a
session z telefonu dopadnou do stejné knihovny.

```bash
lab export build/lab/20260826-0023            # jen vypíše, co by šlo
lab export build/lab/20260826-0023 --send     # teprve tohle odesílá
```

V terminálu je u odesílání pruh podle **bajtů, ne obrázků** — buňky se
velikostí liší i trojnásobně, takže pruh počítaný z kusů by poskakoval:

```
  [████████████░░░░░░░░░░░░] 148/304  612 MB / 1.2 GB  8 MB/s  zbývá 1m14s
```

Když výstup neteče do terminálu (přesměrování, smyčka přes víc běhů), místo
překreslování se vypíše řádek po každé desetině.

V UI je u dokončeného běhu tlačítko; první klik se zeptá, druhý odesílá.
**Odeslání je opt-in schválně** — je to ven z počítače a galerie nemá mazací
endpoint.

Mapování: **jedna buňka = jeden uzel** (prompt, model, seed, jeden obrázek).
Když měl běh předlohu, visí buňky pod kořenovým uzlem s ní (`origin: upload`),
takže je v galerii vidět, z čeho matice vyšla; txt2img buňky jsou kořeny samy
o sobě. Sampler, kroky a cfg se čtou **z odeslaného grafu**, ne z presetu
modelu — po sweepu nebo overridu už preset neplatí a čísla u obrázku musí
sedět na obrázek.

Protokol je content-addressed a idempotentní: druhé odeslání téhož běhu
nepošle ani bajt obrazových dat navíc, jen doplní, co přibylo. Id session i
uzlů jsou UUIDv5 odvozené z id běhu a buňky, takže re-export míří na tutéž
session místo aby vyrobil druhou.

Neodesílá se: běh nanečisto (jsou to šrafy), buňky bez obrázku, buňky
přeskočené při dumpu. A když galerie nezná některý model z běhu (má vlastní
registr, který za appkou zaostává), řekne se to — obrázky dojdou, ale nepůjde
podle nich filtrovat, dokud ten model někdo do galerie nepřidá.

## Jak číst metriky

- **reakce** — vzdálenost od `__baseline` téhož modelu: „změnil ten blok stylu
  vůbec něco?"
- **rozptyl** — průměrná vzdálenost mezi styly v jedné skupině: nízká znamená,
  že model bloky stylů ignoruje.
- **změna proti předchozí hodnotě** — u sweepu: „udělal ten knob něco?"

Všechny tři měří **barvu, ne převzetí stylu**. Slouží k předvýběru; rozhodnout
musí pohled na obrázky. Kalibrace z reálného měření je v `docs/style-matrix.md`.

- **tvář** — ArcFace podobnost největší tváře v buňce k referenci běhu
  (`tools/lab/arcface.py`): 1.0 táž tvář, ~0.6 pořád táž osoba, pod 0.4 jiný
  člověk. Na dlaždici vlevo nahoře (zelená ≥ 0.6, žlutá 0.4–0.6, červená pod
  0.4, „bez tváře“, když detektor nic nenašel), v detailu buňky i s počtem tváří
  a výškou v px, a v `lab score` průměr a minimum po modelech a hodnotách sweepu.

Stejné modely (insightface **antelopev2**), detekce 640×640 a výběr největší
tváře jako `tools/facebench` a bench Kadeřníka, takže čísla sedí na jejich
stupnici: šest buněk benche na Macu vyšlo do 0.006 od hodnot ze SPARKu
(insightface 2.0 vs. 1.0.1 na výsledku nic nemění).

Jak číslo nečíst:

- **Mezi modely ne.** ArcFace je naučený na fotkách; u anime modelů vychází
  blízko nuly (běh `20260911-060721`: juggernaut-xl s InstantID 0.68, flux-manga
  0.32, noobai-xl 0.06) a nízké číslo tam neodliší jiného člověka od nakreslené
  tváře. Porovnávej hodnoty sweepu **v rámci jednoho modelu**.
- **Pod ~40 px výšky tváře** (celá postava v txt2img) je číslo šum.
- Počítá se jen v běhu s referencí (repose, img2img, depth), ne nanečisto.

Nastavení jednou: `make lab-arcface` — venv v `tools/lab/.venv` (insightface,
onnxruntime, OpenCV; první instalace chvíli sestavuje balíčky) a modely
zkopírované ze SPARKu do `~/.insightface/models/antelopev2` (437 MB). Jiné
cesty přes `LAB_ARCFACE_PYTHON` a `LAB_INSIGHTFACE_ROOT`. Bez nastavení běh
doběhne normálně a místo čísel ukáže, co chybí. Jede na CPU, ~0.4 s na buňku;
výsledky se ukládají do `identity.json` v adresáři běhu podle velikosti a času
obrázku, takže `lab score` nad hotovým během nic nepřepočítává a navázaný běh
spočítá jen nové buňky. Starší běh dostane čísla přes `lab score <adresář>`.

## Poznámky k prostředí

- CF Access creds se berou z `.env.local` (`CF_ACCESS_CLIENT_ID`,
  `CF_ACCESS_CLIENT_SECRET`). Bez nich server nastartuje a vysvětlí se —
  běh nanečisto funguje i tak.
- Server poslouchá jen na `127.0.0.1` a mutující požadavky chtějí
  `X-Lab-Token`, protože drží ty creds a jinak by na něj dosáhla kterákoli
  stránka v prohlížeči.
- Prohlížeč nemůže volat ComfyUI přímo: nevrací CORS hlavičky a CF Access
  odmítá preflight (403). Proto ten lokální server.

## Video napříč běhy (`lab video`)

Videa na výšku (1080×1920, H.264, 30 fps — TikTok, YouTube Shorts, Instagram
Reels) z obrázků jednoho nebo víc běhů. Recept v YAML, plán bez renderu,
render v Go (ffmpeg jen kóduje). Všechno lokálně, nic se nikam neposílá.
Plán a zdůvodnění: [`docs/plan-video-studio.md`](../../docs/plan-video-studio.md);
kód `internal/video` (bez HTTP a `Env`), příkazy `video_cli.go`.

### Studio (`/video/`)

`make lab` → odkaz **video →** v hlavičce labu, nebo rovnou
`http://127.0.0.1:8765/video/`. Totéž co terminál, jen s náhledem:

```
┌ lab · video ─ [Stroboskop] [Průlet] [Plátno] [Mix] [Pás] [Matice] [Stěna] ─ jméno  Uložit ─┐
├─ 1 ZDROJ ─────────────┬─ 2 POKRYTÍ ───────────────────────────────┬─ 4 NÁHLED ──────────────┤
│ rodiny běhů (stejné   │ model × styl: teplotní pruh u kolika      │ rám 9:16 z náhledů běhu │
│ prompty), zaškrtnout  │ promptů je obrázek; odškrtnutý model      │ podle téže geometrie    │
│ běhy, přepnout flow   │ vypadne z dlaždic; „Navrhni kombinace“    │ jako render; ▶ v tempu  │
│                       ├─ 3 SKLADBA ───────────────────────────────┤ s prolínačkou, rysky    │
│                       │ obrázek / mřížka, popisky, osy času       │ dílů, bezpečné zóny     │
│                       │ (‹ › pořadí, ~ volně), tempo / do hudby,  │ ♪ hraje skladbu         │
│                       │ dělení;                                   │                         │
│                       │ chybějící role = tlačítka s opravou       │                         │
├───────────────────────┴───────────────────────────────────────────┴─────────────────────────┤
│ 5 RENDER  [Renderovat] [Koncept]  průběh po dílech · Zrušit · videa ▶ · Ve Finderu          │
└─────────────────────────────────────────────────────────────────────────────────────────────┘
```

- Každá změna receptu se hned naplánuje (bez čtení obrázků), náhled
  i souhrn (snímků, délka, shoda stylu, varování) se přepočítají.
- Bez vybraného běhu jsou **Uložit** a **YAML** zašedlé a nahoře je návod;
  když recept nejde naplánovat, náhled řekne proč a žlutý rámeček ve
  *3 Skladba* nabídne role os i šablony s popisem.
- **Pořadí**: řádek *pořadí* u každé osy času (picker / rok / abeceda /
  běh / **plynule**) a u plynulého pořadí o kolik klesl skok mezi snímky.
- **Doplň díry** (pod maticí v *2 Pokrytí*): kolik kombinací model × styl
  × scéna chybí, ze kterého běhu je dokreslit a odhad buněk a hodin GPU.
  **Připravit běh** uloží spec a ukáže příkaz pro SPARK broker; studio samo
  nic nespouští (viz „Doplň díry“ níž).
- **Do hudby**: v řádku *tempo* místo „pevné tempo“ vyber skladbu
  z `build/lab/_video/_audio/` (viz `time.sync` níž). Objeví se řádek
  *do hudby* (snímek na dobu / osminu / takt, od kolikáté sekundy, breakdown,
  posun) s nalezeným BPM; ▶ v náhledu pak hraje skladbu a střídá snímky
  podle jejího času, tedy tam, kde střihne render.
- **Varianty tempa**: do pole napiš třeba `1, 4` — tentýž recept se
  vyrenderuje i v těchto tempech jako sady `<jméno>-1fps`, `<jméno>-4fps`.
- **Uložit** zapíše `build/lab/_video/<jméno>/recipe.yaml`; **YAML** ukáže
  a dovolí upravit recept jako text. Render ve frontě (jeden naráz), průběh
  živě; **Koncept** kreslí z náhledů 320 px.
- Zkratka: `/video/#run=<běh>[,<běh>…]&template=platno` otevře studio
  s vybranými běhy a šablonou.
- UI je Svelte (`web/`), sestavené do `webdist/app` a zkompilované do
  binárky; `make lab` ho přestaví, když se zdroje změnily (`make lab-web`
  ručně). Bez `node` lab běží dál a `/video/` řekne, jak studio sestavit.

### Tahák

```bash
lab video index                                        # rodiny běhů (stejné prompty), modely, počty
lab video suggest  --family <běh> --where flow=txt2img # které modely dát vedle sebe
lab video coverage --runs a,b                          # model × styl: u kolika promptů je obrázek
lab video new --runs a,b --template mix > r.yaml       # kostra receptu (stroboskop|prulet|platno|mix|pas|matice|stena)
lab video plan   r.yaml [--slides]                     # snímky, videa, délky, co vypadlo a proč
lab video render r.yaml [--only jméno-03] [--draft]    # MP4 do build/lab/_video/<jméno>/
lab video beats  _video/_audio/techno.mp3 [--bpm 126]  # tempo, doby, breakdowny skladby (time.sync)
make lab-video RECIPE=r.yaml                           # totéž z kořene repa
lab video pack   r.yaml [--only jméno-03] [--width 720] # .beatpack pro Beat přehrávač v appce
lab video fill   --family <běh> [--where model=…]      # díry: co chybí, z čeho, kolik buněk a minut
lab run --spec build/lab/_video/fill/<soubor>.json     # spustí uložený spec (přes sparkctl exec)
```

Přepínače smí stát i za souborem. `--draft` kreslí z náhledů 320 px (rychlý
koncept). Vedle videí se uloží `recipe.yaml` a `storyboard.json` (souhrn
plánu) — z čeho video vzniklo, zůstane u něj. Ukázky receptů:
`candidates/video-examples.yaml`. Ve Finderu: `open build/lab/_video/<jméno>`,
do telefonu AirDropem.

### Jak to funguje

```
  ZDROJ             VÝBĚR            ROLE OS                 SNÍMEK              ČAS A SOUBORY
  source.runs  ──→  select     ──→   frame.tiles  (dlaždice) ──→ 1 obrázek  ──→  time.rate, fade
  source.family     model, styl,     time.axes    (čas)          nebo mřížka     output.split
  (stejné prompty)  flow, prompt…    output.per   (video na…)    title,          output.per → víc videí
                                     time.loose   (volně)        captions        max_seconds
```

**Pravidlo rolí** — jediné, které je potřeba si pamatovat: každá osa, která má
po výběru víc hodnot, má právě jednu roli. Osy jsou `model`, `style`,
`prompt`, `character` (postava), `prefix`, `flow`, `variant` (hodnota sweepu).
Když roli nemá, `plan` řekne hodnoty a tři opravy (do času, video na každou
hodnotu, nebo vybrat jednu). Bez `time.axes` se čas doplní sám: prompt,
postava, prefix, styl, flow, sweep, model — co z toho nemá jinou roli.

```yaml
name: mix                         # jméno; díly mix-01, mix-02…, s per mix-<hodnota>
source: {runs: [a, b, c]}         # nebo {family: a}
select: {model: [m1, m2, m3], flow: txt2img}     # pořadí = pořadí dlaždic
frame:  {tiles: model, title: prompt, captions: [model, style]}
time:   {axes: [prompt, style], loose: [style], pair: kind, rate: 2, fade: 0.2}
output: {split: {seconds: 60, at: prompt}}
```

### Zdroj a výběr

- **Prompt je scéna, ne text.** Běhy s promptovým souborem se spojí podle id
  položky (`promptBody`), i když je text pro každou rodinu modelů jiný. Postava
  a prefix jsou osa jen tam, kde v jednom běhu rozlišují sloupce; jediná
  postava běhu patří k jeho nastavení. `source.prompt_identity: column` spojuje
  podle celého popisku sloupce.
- **Stejný obrázek ve dvou bězích** (stejný model, prompt, styl…): bere se
  `source.prefer: first | newest | error`. Liší-li se nastavení (seed, postava,
  síla úpravy), plán to vypíše — jsou to jiné obrázky.
- **Výběr**: `select.<osa>` je hodnota, seznam (pořadí = pořadí dlaždic/času)
  nebo `{only: […], not: […]}`; u stylů navíc `{kind: [culture | artist | medium]}`.
- `select.min_reaction: 0.15` nechá jen obrázky, kde styl něco udělal —
  barevná vzdálenost od obrázku bez stylu z `metrics.json` (`lab score`).
  Baseline zůstává; běh bez metrik se nefiltruje a plán to řekne. Metrika
  měří barvu, ne převzetí stylu: je to předvýběr, ne verdikt.
- 0bajtový soubor (nedostažený obrázek starších běhů) je chybějící obrázek.

### Pořadí (`time.axes`, `time.order`)

```
time.axes: [prompt, style]               time.axes: [style, prompt]
prompt 1 ─┬─ bez stylu                   bez stylu ─┬─ prompt 1
          ├─ Lascaux                                ├─ prompt 2
          └─ …                                      └─ …
prompt 2 ─┬─ bez stylu                   Lascaux ───┬─ prompt 1
          └─ …                                      └─ …
split řeže mezi prompty                  split řeže mezi styly (split.at)
```

Styly jdou v pořadí pickeru appky (baseline „bez stylu“ první); `time.order:
{style: year}` podle roku, `{style: label}` abecedně. `[style, model]` bez
dlaždic je stroboskop: u každého stylu všechny modely po sobě.

**`order: {style: smooth}`** (jde u každé osy) seřadí hodnoty tak, aby
sousední snímky byly barevně co nejblíž — průlet a stroboskop pak plynou
místo přeskakování. Každá hodnota = průměrný barevný histogram jejích
náhledů (512 košů, tatáž míra jako `metrics.json`), vzdálenost kosinová,
trasa nejbližší soused + 2-opt jako otevřená cesta (`internal/video/smooth.go`).
Pořadí je jedno pro celý recept (u `per: [model]` mají všechna videa stejné).
„Bez stylu“ zůstane první. `plan` i studio ukážou průměrný skok mezi sousedy
před a po (např. 310 stylů: 0,68 → 0,23). Histogramy se kešují v
`build/lab/_video/.index/hist-<běh>.gob`; první plán nad 1 866 obrázky ~10 s,
další ~1 s.

### Snímek: jeden obrázek, nebo mřížka

```
 bez dlaždic              tiles: model (auto)     tiles: model, cols: 3   tiles: model, cols: 1
┌──────────────────┐     ┌──────────────────┐     ┌──────────────────┐    ┌──────────────────┐
│░░[ titulek ]░░░░░│     │ [   titulek    ] │     │ [   titulek    ] │    │                  │
│░░ ┌ styl ┐ ░░░░░░│     │┌───────┐┌───────┐│     │┌────┐┌────┐┌────┐│    │  ┌────────────┐  │
│░░ └model ┘ ░░░░░░│     ││   A   ││   B   ││     ││ A  ││ B  ││ C  ││    │  │     A      │  │
│░┌──────────────┐░│     │└───────┘└───────┘│     │└────┘└────┘└────┘│    │  └────────────┘  │
│░│   obrázek    │░│     │┌───────┐┌───────┐│     │┌────┐┌────┐┌────┐│    │  ┌────────────┐  │
│░│  (contain)   │░│     ││   C   ││   D   ││     ││ D  ││ E  ││ F  ││    │  │     B      │  │
│░└──────────────┘░│     │└───────┘└───────┘│     │└────┘└────┘└────┘│    │  └────────────┘  │
│░ rozmazané pozadí│     │  …               │     │                  │    │                  │
└──────────────────┘     └──────────────────┘     └──────────────────┘    └──────────────────┘
```

- **Bez dlaždic**: `frame.fit: contain` (výchozí) ukáže celý obrázek na jeho
  rozmazané ztmavené kopii, `cover` ořízne na výšku.
- **`frame.tiles`**: jeden snímek = jedna hodnota časových os, v něm dlaždice
  pro každou hodnotu osy dlaždic. Model má po celé video stejnou dlaždici,
  chybějící obrázek je prázdný rámeček — nebo se snímek zahodí
  (`time.complete: true`, výchozí). `frame.cols: auto` vybere rozložení
  s největšími obrázky; `cols: 1` pod sebou, `cols: N` vedle sebe.
  `time.rate` je pak snímků (stylů) za vteřinu.
- **`frame.reference: true`**: první dlaždice je předloha — u repose
  a img2img referenční fotka běhu, u restylu fotka pozice, ze které obrázek
  vznikl. Chybějící předloha snímek neúplným nedělá.
- **Popisky**: `frame.title` (none | auto | osa) je pruh nahoře, vždy dva
  řádky vysoký, aby mřížka neposkakovala. `frame.captions` (none | auto |
  [osy]) jsou řádky pod dlaždicí; bez dlaždic box „styl / model“. Text sedí
  pod záložkami, které TikTok a Shorts kreslí nahoře, mřížka končí nad místem
  pro jejich titulek dole. Písmo je Go font zabudovaný v binárce.
- **Geometrii** (`layout`) počítá plán; render (a náhled ve studiu) ji jen
  kreslí. `plan` varuje, když jsou dlaždice pod 220 px.

### Pás, matice a stěna (`frame.page`, `frame.rows`, `frame.motion`)

Pevná stránka ŘxS dlaždic, kterou se stránkuje přes hodnoty os dlaždic —
model × styl z jednoho běhu bez `strobe.py`. Ve studiu *snímek → stránky*
(osa sloupců, osa řádků, stránka ř×s, pohyb); šablony **Pás**, **Matice**,
**Stěna**.

```
 pás (page: 1x5)          matice (rows: model,       stěna (motion: rows)    vlna (motion: snake-in)
                          page: 4x5)
┌──────────────────┐     ┌──────────────────┐     ┌──────────────────┐    ┌──────────────────┐
│ [    model     ] │     │ m1 ▢ ▢ ▢ ▢ ▢     │     │ ←▢▢▢▢▢▢▢▢← m1    │    │ ■■■■■■■■         │
│                  │     │ m2 ▢ ▢ ▢ ▢ ▢     │     │ →▢▢▢▢▢▢▢▢→ m2    │    │ ■▢▢▢▢▢▢■  ■ = už │
│ ▢ ▢ ▢ ▢ ▢        │     │ m3 ▢ ▢ ▢ ▢ ▢     │     │ ←▢▢▢▢▢▢▢▢← m3    │    │ ■▢▢▢▢▢▢■  další  │
│ styly 1–5, pak   │     │ m4 ▢ ▢ ▢ ▢ ▢     │     │ …  řada = model, │    │ ■■■■▢▢▢■  stránka│
│ 6–10, … pak další│     │ styly 1–5 → 6–10 │     │ jedou její styly │    │ had dovnitř      │
│ model            │     │ → … → m5–m8 …    │     │ dokola           │    │                  │
└──────────────────┘     └──────────────────┘     └──────────────────┘    └──────────────────┘
```

```yaml
# pás: jeden model na snímku, styly po pěti, pak další model
frame: {tiles: style, page: 1x5, title: model, captions: [style]}
time:  {axes: [model], rate: 1, fade: 0.15}
---
# matice: řádek = model, sloupec = styl; stránky stylů, pak další blok modelů
frame: {tiles: style, rows: model, page: 4x5, captions: [model, style]}
time:  {rate: 0.5, fade: 0.15}
---
# stěna: řady jedou (lichá doleva, sudá doprava), rate = dlaždic za vteřinu
frame: {tiles: style, rows: model, page: 7x8, motion: rows}
time:  {rate: 1, fade: 0}
---
# vlna: had překlápí dlaždice na další stránku stylů; fade = podíl snímku, kdy vlna běží
frame: {tiles: style, rows: model, page: 7x8, motion: snake-in}
time:  {rate: 0.4, fade: 0.8}
```

- `frame.tiles` je osa sloupců, `frame.rows` osa řádků — obě jsou role
  (pravidlo rolí platí, model v `rows` už nesmí do `time.axes`). Bez `rows`
  plní osa sloupců stránku po řádcích (`page: 2x3` = šest stylů).
- **Pořadí stránek**: bloky řádků vně, stránky sloupců uvnitř, to celé pro
  každou hodnotu `time.axes`. Poslední stránka se doplní od začátku, jen když
  má osa víc stránek (jedna neúplná stránka nechá prázdná místa).
- `time.complete: true` tu vynechá **sloupce**, kterým v některém řádku chybí
  obrázek (počítá se jako „neúplné“); prázdná buňka je jinak prázdný rámeček.
- **`motion: rows`**: snímek = posun o jednu dlaždici, řady se mezi snímky
  plynule posouvají, smyčka přes všechny hodnoty sloupců navazuje. Řada =
  hodnota `rows` (víc modelů než řad = další blok). Bez `rows` jen `page: 1xN`
  (pás jede). **`motion: cols`**: sloupec = styl, jedou modely nahoru a dolů
  (potřebuje `rows`). `rate` je rychlost v dlaždicích za vteřinu, `fade` se
  nebere.
- **Vlny** `zigzag` (řádek po řádku cik-cak), `snake-in` (spirála zvenku
  dovnitř), `snake-out` (zevnitř ven), `diagonal` (po úhlopříčkách): poslední
  `fade` podíl každého snímku vlna převrací buňky na další stránku.
- Nejde s `frame.cols` (sloupce dává `page`), `frame.reference` a `time.loose`.
  Mřížka sedí v bezpečné zóně jako ostatní; popisky pod dlaždicí se zkrátí
  výpustkou. Varování o malých dlaždicích tu neplatí — stěna je drobná schválně.
- Render kreslí zmenšené dlaždice jednou (cache), stěnu skládá z plátna o krok
  širšího/vyššího; náhled ve studiu kreslí tutéž geometrii (`layout.grid`,
  `stepX/Y`, `wave`) a při ▶ posouvá řady v tempu.

### Stejný prompt, jiné styly (`time.loose`, `time.pair`)

Pro běhy se stejnými prompty a jinými styly: dlaždice sdílí prompt a styl se
mezi nimi smí lišit. Párování po příčkách:

```
pair: exact   jen styly, které mají všechny dlaždice (aspoň „bez stylu“)
pair: kind    + stejný druh stylu (kultura / umělec / médium) s nejbližším rokem
pair: order   + zbytek v pořadí pickeru
```

`plan` vypíše, kolik snímků vzniklo na které příčce („shoda volné osy:
přesná 3 %, stejný druh 97 %“) — tak se pozná, jestli jsou dlaždice aspoň
trochu podobné, dřív než se cokoli vyrenderuje. Co dát vedle sebe, řekne
`lab video suggest` (úplné snímky striktně i volně pro každou kombinaci).

### Čas a soubory

```
rate: 2, fade: 0.25          (snímek = 1/rate s = 0,5 s)
 snímek 1           snímek 2           snímek 3
├──────────────╱╲──────────────╱╲──────────────┤
               └┘ prolínačka = fade × 0,5 s     fade: 0 = tvrdý střih

output.split: {seconds: 60, at: prompt}
 prompt 1 │ prompt 2 │ prompt 3 ║ prompt 4 │ prompt 5 ║ prompt 6 …
 └────── jméno-01.mp4 ≤ 60 s ──┘└── jméno-02.mp4 ───┘└─ jméno-03 …
```

- `time.rate` 0–`output.fps`; obrázek přes celou obrazovku snese 4–8/s,
  mřížka šesti modelů 1–2/s. Délka ≈ snímků ÷ rate.
- `output.split` řeže jen mezi hodnotami osy `at` (výchozí vnější osa času);
  skupina delší než limit dostane video sama. `output.per: [model]` udělá
  samostatnou sadu na každou hodnotu. `output.max_seconds` zkrátí rovnoměrným
  výběrem (u stroboskopu po celých stylech).
- `output.crf` (18; 23 ≈ poloviční soubor), `output.audio` (zvuková stopa,
  ořízne se), `output.size` (`1080x1350` pro 4:5), `output.encoder:
  videotoolbox` (hardwarové kódování na Macu: šetří procesor, větší soubor).
- Díl se zapisuje do `.part.mp4` a přejmenuje až hotový; Ctrl+C render
  zruší a rozdělaný soubor smaže.

| Limity platforem | TikTok | YouTube Shorts | Instagram Reels |
|---|---|---|---|
| Délka | do 10 min | **do 3 min** (delší = běžné video) | do 3 min |
| Nahota | stáhne | stáhne | stáhne |

`plan` varuje u dílu nad 180 s.

### Do hudby (`time.sync`)

Snímky se střídají na kopák skladby místo pevného `rate`. Skladbu dej do
`build/lab/_video/_audio/` (MusicStudio / SPARK, nebo cokoliv s pravidelným
kopákem); je to zároveň zvuk videa.

```yaml
time:
  axes: [style]
  fade: 0                  # na kopák tvrdý střih
  sync:
    audio: _video/_audio/techno-126bpm-seed4242.mp3   # relativně k build/lab, nebo absolutně
    every: 1               # dob na snímek: 0.25 šestnáctina, 0.5 osmina, 1 doba, 4 takt
    start: 44              # od které sekundy skladby hraje každé video
    breakdown: 2           # kde kopák zmizí: dob na snímek + prolínačka; 0 = beze změny
    # bpm: 126             # zúží hledání tempa na ±4 % (proti půlenému tempu)
    # offset: 0.02         # posune všechny střihy (s, + později), kdyby oko nesouhlasilo
output: {split: {seconds: 15}}
```

```
skladba od start ─▶
kopák   │   │   │   │   │   │   │   │               │   │   │   │
doby    ▲   ▲   ▲   ▲   ▲   ▲   ▲   ▲   ·   ·   ·   ▲   ▲   ▲   ▲
snímky  ├─1─┼─2─┼─3─┼─4─┼─5─┼─6─┼─7─┼─8─────╱╲──9────╱╲10─┼11─┼12─┤
                                        └ breakdown: 2 doby, prolínačka ┘
 díl končí na hranici taktu; další díl hraje skladbu znovu od start
```

- **Detekce** (`internal/video/beats.go`, Go nad ffmpeg): mono 11 kHz,
  obálka v pásmu 30–75 Hz (výš už v technu hraje offbeatová basa a střih by
  padal o půl doby vedle), nástupy, tempo autokorelací 90–180 BPM, pak
  perioda a fáze mřížky laděné přes celou skladbu najednou — po minutě se
  nic neposune. Breakdown = aspoň 8 dob se slabým kopákem; začátek taktu
  podle první doby po breakdownu. Výsledek v
  `build/lab/_video/.index/beats-*.json`.
- **Plán**: díl trvá nejvýš do konce skladby (nebo `output.split.seconds`)
  a dělí se přednostně na změně vnější osy, která padne na takt; poslední
  snímek dílu drží do dalšího taktu. `storyboard.json` nese u dílu `times`
  (začátky snímků), `fades` a `audioStart`, u plánu `sync` (BPM, délka,
  breakdowny).
- **Render**: střih je na snímku videa nejbližším k době (při 30 fps ≤ 17 ms),
  zaokrouhlení se nesčítá; zvuk od `start`, poslední sekunda se ztlumí.
  Snímek kratší než dva snímky videa (osmina při 240 BPM…) `plan` hlásí.
- `time.rate`, `output.max_seconds` a varianty tempa se se `sync` neberou;
  `output.audio` smí být jen tatáž skladba.
- `lab video beats soubor` ukáže BPM, první dobu, breakdowny a sílu kopáku
  po taktech — první, co zkusit, když střih „neladí“.

### Beat balíček pro appku (`lab video pack`)

Stejný recept jako pro render, ale místo MP4 jeden soubor
`build/lab/_video/<jméno>/<jméno>.beatpack` (zip): snímky jako JPEG
(výchozí šířka 720 px, `--width 0` = jako video) a `manifest.json`
s počtem dob na snímek. U receptu s `time.sync` se doby spočítají z časů
střihů a BPM skladby (osmina = 0.5, takt = 4, breakdown podle `breakdown`),
bez `sync` je každý snímek jedna doba. Zvuk se nebalí, hraje ho okolí.
Appka (Beat přehrávač, ikona vlny v Chatu) střídá snímky na beat
z mikrofonu, viz `docs/video.md`.

```bash
lab video pack r.yaml                      # všechny díly
make lab-video-pack RECIPE=r.yaml ONLY=stroboskop-01 WIDTH=540
open build/lab/_video/<jméno>/             # .beatpack AirDropem do telefonu
```

### Doplň díry (`lab video fill`)

Každý běh kreslil jiné styly, takže úplných snímků je málo. Žebřík párování
to jen obchází; skutečná oprava je dokreslit, co chybí.

- **Co je díra.** V rámci každé flow × prefixu × postavy, kterou běhy mají,
  se čeká každý model × každý styl × každá scéna z výběru (výběr ve
  *2 Pokrytí* platí: odškrtnutý model se nedoplňuje). Co nemá obrázek, je díra.
- **Šablona.** Spec se zkopíruje z běhu výběru, který umí dokreslit nejvíc
  děr (shoda se dělí nově vzniklým). Odtud se převezme seed, negativ,
  předloha, LoRA, postavy i `prompt-bodies.json`, takže nové obrázky mají
  stejné nastavení jako staré. Zúží se modely, styly a flow a `only` vyjmenuje
  přesně chybějící buňky. Dump vyrobí celý součin, `keepOnly` v manifestu
  nechá jen díry a fotky pozice, na kterých stojí.
- **Co nejde.** Scéna, kterou promptový soubor šablony nemá, cizí prefix nebo
  postava a flow, kterou šablona nejela. Studio ukáže počet podle důvodu.
  Běhy s prompty psanými do pole (bez scén) a se sweepem nedoplní vůbec.
- **Spuštění.** GPU jde jen přes broker, proto studio jen uloží spec do
  `build/lab/_video/fill/` a dá příkaz `sparkctl exec ol1nllm comfyui <min> …
  -- go run . run --spec …`. Minuty jsou odhad × 1,3 + 15. Po doběhu ↻ nahoře
  načte nový běh a díry v pokrytí zmizí.

### Mozaiky z jednoho běhu (`strobe.py`)

Pás, mřížku i stěnu (všechny pohyby) dnes umí i studio a `lab video`
(šablony Pás, Matice, Stěna, viz `frame.page` výš) — s náhledem, 9:16,
titulky a hudbou. `tools/lab/strobe.py` (Python + Pillow + ffmpeg) zůstává
pro rychlé video rovnou z `<běh>/img/` bez receptu, v rozměru mřížky místo
9:16; výstup jde do `<běh>/strobe/*.mp4` (`--gif` přidá GIF).

```bash
S="python3 tools/lab/strobe.py build/lab/<běh>"
$S single --across models --style vangogh-arles --with-ref  # 1 okno, napříč modely (první snímek předloha)
$S single --model juggernaut-xl                             # 1 okno, napříč styly
$S strip  --model juggernaut-xl --cols 5                    # pás 1×5, styly po pěti
$S grid   --rows 5 --cols 5                                 # řádek model, sloupec styl, stránkuje
$S wall   --anim rows       # 10×10: lichá řada doleva, sudá doprava (řada = model)
$S wall   --anim cols       # sloupce nahoru/dolů (sloupec = styl, jedou modely)
$S wall   --anim zigzag     # vlna překlápí dlaždice cik-cak na další stránku stylů
$S wall   --anim snake-in   # had po spirále dovnitř (snake-out ven, diagonal úhlopříčně)
```

Ladění: `--hold` (s na stránku/obrázek, 0.4), `--speed` (dlaždic/s u
rows/cols), `--wave` (s na průchod vlny), `--loops`, `--width` (1080),
`--gap`, `--labels on|off`, výběr a pořadí `--models a,b --styles a,b`,
`--no-baseline`, u běhu s víc flow `--flow repose`.

### Index a cache

`build/lab/_video/.index/<běh>.json`, platí podle velikosti a času manifestu;
které obrázky existují, se čte pokaždé (běžící běh je vidět hned). Studený
průchod ~25 s (manifesty mají stovky MB), teplý ~1 s; `lab video index
--refresh` cache zahodí. Nové běhy nesou `promptPrefix` a `character` v buňce
(`dump.dart`), u starých se odvozují z popisku sloupce.

## Kompletní matice z jedné fotky (`complete.sh`)

```bash
nohup make lab-complete REF=foto.jpg > build/lab/complete.log 2>&1 &
```

Repose s přenosem tváře z fotky přes všechno, co registry mají: každý SDXL
model × každý styl (kultury, epochy i umělci) a na čtyřech modelech, které
danbooru tagy opravdu znají (NoobAI, Illustrious, WAI, Animagine; `TAG_MODELS`),
každý nativní umělec a každá nativní postava. Celé seznamy jsou ~20 000 buněk
(14 modelů × 83, 4 × 979, 4 × 3 867), tedy týdny GPU — skript je proto stavěný na to, aby běžel
bez dozoru:

- **Strop 400 buněk tu neplatí.** Žije v odhadu, který kontroluje jen server
  pro UI; `lab run` z terminálu se na něj nikdy neptal.
- **Jeden běh na část**: `complete-<jméno>-styles`, `-artists-<model>`,
  `-characters-<model>`. Každý je samostatná session v galerii a samostatná
  mapa stylů; největší má 3 868 buněk, což je velikost, kterou lab už zvládl.
- **Okna.** Pracuje jen v hodinách, kdy na SPARKu běží ComfyUI (`WINDOWS`,
  výchozí 07:10–12:50 podle rozvrhu z 2026-10-08), a jen když ComfyUI opravdu
  odpovídá. Na konci okna lab zastaví, v dalším naváže (`lab resume`). Stejně
  naváže, když skript zabiješ a pustíš znovu se stejnou fotkou.
- **Sdílené GPU.** Před každou buňkou čeká na prázdnou frontu ComfyUI (cizí
  úloha má přednost), po buňce nechá 2,5 s (`PAUSE`) a běh zastaví, když
  buňka trvá déle než 120 s (`MAX_CELL`; první po výměně checkpointu 300 s,
  `MAX_FIRST_CELL`) — to ComfyUI spadl na CPU, a celá matice tím končí. V runneru
  to řídí `LAB_SHARED_PAUSE` a `LAB_MAX_CELL_SECONDS`; platí i pro `lab resume`.
- **Teplota.** Jednou za minutu si přečte nejteplejší zónu SPARKu
  (`~/ops/thermal.csv`, sloupec `zone_max_c`, přes `ssh
  sync-spark-99bb_local` — alias `spark` bez Tailscale nepřeloží); od 95 °C
  nepustí další buňku, dokud neklesne pod 90 °C (`LAB_THERMAL_CMD/MAX/RESUME`,
  ve skriptu `THERMAL_CMD/MAX/RESUME`). Pojistka je v runneru, takže platí pro
  **každý** běh — `lab run`, `lab resume`, UI i tenhle skript — a je
  **fail-closed**: třikrát po sobě nečitelná teplota buňku pozdrží, dokud se
  číslo nevrátí (UI to ukáže ve zprávě běhu). Vypnout jde jen výslovně,
  `LAB_THERMAL_CMD=""`. Proč: 2026-11-23 SPARK třikrát spadl při plné zátěži
  SDXL (SoC 96–97 °C) — skript volal nepřeložitelný alias a pojistka tiše
  pokračovala, resume a UI ji neměly vůbec. První hodina (2026-10-09, tři
  souběžné zátěže): zóna průměr 89 °C, maximum 95,2 °C, bez throttlingu.
- **Jeden běh naráz.** Generovat smí na tomhle Macu jen jeden běh labu
  (`flock` na `~/Library/Caches/ol1n-lab/generate.lock`; tunel i LAN vedou na
  týž SPARK, proto zámek nezávisí na URL). Druhý skončí hned s chybou, kdo
  generuje. Týž den se běh z UI a `lab resume` prokládaly: každý bral úlohu
  toho druhého jako cizí, pauzy zmizely a GPU jelo naplno.
- **Bez FLUXu.** Bere jen modely s generickým SDXL grafem; které to jsou a
  které čtou tagy, říká registr, které jsou nainstalované, ComfyUI.
- **Tvář** (`FACE`, výchozí `faceid` — lehčí a rychlejší; `instantid` jde
  zapnout). Fotka bez rozpoznatelného obličeje shodí hned první buňku
  („No face detected“) a tím celou matici, místo tisíců stejných chyb.
- **Umělci a postavy** se berou z `candidates/native-*.yaml` (zatím na větvi
  `lab/prompt-candidates`, skript si je odtud přečte), ale bez jejich námětu:
  položka je jen tag (`artist:…`, `postava, série`) a před každou jde `TAGS`.
  Námětem je fotka.
- **`TOP=100`** vezme jen sto umělců a sto postav s nejvíc díly na danbooru
  (`candidates/native-*-ranked.tsv`; pořadí stáhne `danbooru_top.py`, počty
  jsou z 2026-10-09). To je matice na týden: 14 × 83 + 4 × 101 + 4 × 101 =
  1 970 buněk. U 269 postav se tag na danbooru nenašel a jsou na konci pořadí.
- `DRY=1 TOP=3` projede celý postup nanečisto, bez ComfyUI a bez čekání na okno.

První den pusť jen hodinu (`WINDOWS="07:10-08:10"`), ať je vidět, co to dělá
s teplotou stroje.

