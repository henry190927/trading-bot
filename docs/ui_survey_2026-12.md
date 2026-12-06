# UI 元件與設計系統調查 2026-12

調查日期:2026-12-06。所有版本號與日期都是當天查證過的。npm 版本取自 `registry.npmjs.org`,以 package 頁面當出處。瀏覽器支援取自 caniuse 和 Chrome、web.dev 的文件。交易網站的設計數字是當天從各站實際提供的 CSS 量出來的,檔名帶 hash,之後會變。

上次稽核(`docs/ux_audit_2026-12-01.md`)處理的是**一致性**:尺寸、圓角、focus 環、hover 狀態都統一了。但下拉清單本身還是 macOS 系統選單(稽核 B 節第 5 點寫明「CSS 改不了」),自訂 listbox(B-6 / E1)也延後了。這份報告處理稽核沒碰的部分:**控制項本身的質感**。

---

## 一頁摘要

先講結論。2026 年最精緻的 select 不必靠元件庫。**原生的可自訂 select(`appearance: base-select`)已經能在你實際用的兩個瀏覽器上跑**:macOS Chrome 135 以上,以及 iPhone Safari 27 以上。iPhone 11 Pro Max 可以升 iOS 27,Apple 在 WWDC 2026 宣布 iOS 27 支援的機型和 iOS 26 一樣([MacRumors](https://www.macrumors.com/2026/06/08/ios-27-supports-iphone-11-newer/))。它是純 CSS,不需要 build,不支援的瀏覽器會退回現在的樣子。這正好適合我們這種「Go template、沒有 npm」的架構。

### 建議前三名(依優先序)

| # | 做什麼 | 工作量 | 畫面上會變什麼 |
|---|---|---|---|
| 1 | **16 個 `<select>` 改用原生可自訂 select**:`appearance: base-select` 加上 `::picker(select)`、`::checkmark`、`@starting-style` 開合動畫。先只對 `(pointer: fine)`(桌面)生效 | 0.5 到 1 天,純 CSS,零 JS | macOS 灰底系統選單換成我們自己的深色/淺色浮層:1px 細邊、`--shadow-pop` 陰影、30px 選項列、右側勾號、鍵盤高亮用 `--wash-blue`、120ms 淡入。選項還能放內容,例如結果選單的 tp2 加綠點、stop 加紅點 |
| 2 | **標的選單改成可搜尋的 combobox**(也就是稽核的 E1):用 Popover API、CSS anchor positioning,重用 `partials.html` 裡 ⌘K 調色盤(`.cmdk-*`)已有的搜尋和排序邏輯。原生 `<select>` 留在 HTML 裡,當資料來源和沒有 JS 時的退路 | 2 到 3 天,約 150 到 250 行自己的 JS 和 CSS | `#chart-symbol` 和 journal/validate 的 `#symbol`:打字就能篩選,依資產類別(crypto / us-stock / fx…)分組,每列附 `.ui-tag` 和最新價。手機上沿用 `.layer-menu` 已有的底部 sheet |
| 3 | **質感 token 層加控制項打磨**:補灰階步階(border / border-hover / border-strong)、`--shadow-pop`、`--r-xs`/`--r-inner`、動作時間 token。三選一的小 select 改成 segmented。hover 改成「立即亮、慢慢退」。修掉 14 處在淺色主題下看不到的白色半透明 | 2 到 3 天 | 選單、浮層、modal、表格列有一致的深度和節奏。`.ui-btn` 的 hover 不再靠 `filter: brightness()`。淺色主題下 ticker 和選單計數的 hover 終於看得到 |

**不建議**:改寫成 React 或 shadcn、整套導入 web component 設計系統、引入需要 Tailwind 的套件。原因寫在「建議路線」最後。

---

## 1. Select / combobox 方案比較

### 1.1 先釐清平台現況(2026-12)

| 平台功能 | 支援狀況 | 對我們的意義 |
|---|---|---|
| **可自訂 select**(`appearance: base-select`、`::picker(select)`、`::picker-icon`、`option::checkmark`、`<selectedcontent>`) | Chrome / Edge 135 起支援;**Safari 和 iOS Safari 27 起支援**;Firefox 149 到 164 都是「預設關閉」;Samsung Internet 29 起支援([caniuse](https://caniuse.com/mdn-css_properties_appearance_base-select))。Safari 27 同時提供 `<selectedcontent>`([Blake Crosley 整理 WebKit 公告](https://blakecrosley.com/blog/customizable-select-safari-27)) | 你的桌面 Chrome 和 iPhone(升到 iOS 27 之後)都支援。不支援的瀏覽器會退回原生 select,不會壞 |
| 可自訂 select 的已知注意事項 | 啟用之後,手機上**不再用原生選單,改用網頁繪製的 top-layer 清單**(例如 iOS 的滾輪就沒了)。select 不再依最長選項自動決定寬度。舊瀏覽器會剝掉 option 裡非文字的內容,所以文字本身要能看懂([Chrome for Developers](https://developer.chrome.com/docs/modern-web-guidance/guides/forms/branded-select-styling)) | 第一階段只在 `(pointer: fine)` 啟用,手機保留原生滾輪。`.chart-select` 要給固定寬度 |
| **Popover API**(`popover`、`popovertarget`、light dismiss、top layer) | 2025-01-27 起 Baseline Newly available,Safari 18.3 修好行動版 light dismiss 後才達標([web.dev](https://web.dev/blog/popover-baseline)、[MDN](https://developer.mozilla.org/docs/Web/API/Popover_API)) | 自訂 listbox 的開關、Esc 關閉、點外面關閉、z-index 都不用自己寫 |
| **Invoker commands**(`command`、`commandfor`) | Chrome 135、Firefox 144、Safari 26.2,MDN 標為 Baseline 2025(2025-12 起)([MDN](https://developer.mozilla.org/docs/Web/API/Invoker_Commands_API)、[caniuse](https://caniuse.com/wf-invoker-commands)) | 開關 popover 或 dialog 可以不用寫 JS |
| **CSS anchor positioning** | Firefox 147(2026-01-13)出貨後,web.dev 宣布 Baseline Newly available([web.dev 2026-01](https://web.dev/blog/web-platform-01-2026))。caniuse 把 Safari 26.0 到 26.x 標為 partial,27 起完整支援;Chrome 125 起、Firefox 147 起標為 partial,指的是部分子功能([caniuse](https://caniuse.com/css-anchor-positioning)) | 浮層能貼著觸發鈕定位,不用 Floating UI。但 iOS 26 還是 partial,要寫 `@supports` 退路。手機本來就該用底部 sheet,所以影響不大 |
| `@starting-style` 和 `transition-behavior: allow-discrete` | 2024-08 起 Baseline(Firefox 129)([web.dev](https://web.dev/blog/baseline-entry-animations)) | popover 或 picker 從 `display:none` 出現時可以做淡入或縮放動畫 |
| Anchor polyfill(`@oddbird/css-anchor-positioning`) | 0.10.2(2026-08-18),gzip 後約 **41 KB**(實測)([npm](https://www.npmjs.com/package/@oddbird/css-anchor-positioning)) | 太重,不建議。用 `@supports` 退回 sheet 就好 |

### 1.2 方案比較表

「no-build 適配」的意思是:能不能用 `<script>` 或 `<link>` 直接放進 `cmd/web/static/`,用 go:embed 出貨,不需要 npm 或 bundler。

| 方案 | 做法 | no-build 適配 | a11y / 鍵盤 | 手機行為 | 用我們的 CSS token 上色 | 大小(gzip,實測) | 維護 / 最新版 | URL |
|---|---|---|---|---|---|---|---|---|
| **原生可自訂 select** `appearance: base-select` | 原生 HTML + CSS | **是** | 瀏覽器內建:原生 select 的語意、typeahead、表單送出全部保留 | 啟用後是網頁繪製的清單,不是 iOS 滾輪。可以用 media query 限定只在桌面啟用 | **完全可以**:`::picker(select)`、`option`、`::checkmark` 都是一般 CSS | 0 | Chrome 135+、Safari 27+;Firefox 未預設開啟 | [caniuse](https://caniuse.com/mdn-css_properties_appearance_base-select)、[Chrome 指南](https://developer.chrome.com/docs/modern-web-guidance/guides/forms/branded-select-styling) |
| 現況:原生 select + `appearance:none` | 原生 | 是 | 原生 | iOS 滾輪 | 只能改觸發鈕,清單是 OS 畫的 | 0 | — | `style.css` 的 Controls (batch B) 段 |
| **自己寫 combobox**(Popover + anchor + ARIA APG combobox 模式) | vanilla | **是** | 看你怎麼寫。照 APG 做:`role=combobox`、`aria-activedescendant`、方向鍵、Home/End、Enter、Esc | 自己決定:建議用底部 sheet,沿用 `.layer-menu` 的手機版 | 完全可以 | 自己寫,約 3 到 5 KB | Popover 是 Baseline 2025;anchor 見上表 | [MDN Popover](https://developer.mozilla.org/docs/Web/API/Popover_API) |
| **Basecoat** select.js | vanilla JS,CSS 是 shadcn 風格(Tailwind) | **是**:有預先 build 好的 CDN CSS 和 JS,不需要 Tailwind runtime([安裝文件](https://basecoatui.com/installation/)) | 實際讀過 `select.min.js` 原始碼:處理 ArrowUp/Down、Home、End、Enter、Escape、Space、Tab,用 `aria-activedescendant`、`aria-selected`,有 filter/search。支援 group 和多選([元件文件](https://basecoatui.com/components/select/)) | popover 清單,沒有原生 picker。手機行為文件沒寫 | JS 可以單獨用,自己寫 CSS 套在它的 markup 上。它的 CSS 用 shadcn token 命名,跟我們的不同 | JS:runtime 1.1 KB + select 3.1 KB。CSS:30.6 KB | 1.3.0(2026-11-23),MIT,4.5k stars([npm](https://www.npmjs.com/package/basecoat-css)、[GitHub](https://github.com/hunvreus/basecoat)) | basecoatui.com |
| **Tom Select** | vanilla,包住原生 select 做增強 | **是**(jsDelivr) | 原始碼裡有 `role=combobox`/`listbox`、`aria-activedescendant`、`aria-expanded`;首頁只寫「Accessible」([首頁](https://tom-select.js.org/)) | 自訂下拉。官方只寫了「Touch Support」 | 要覆寫它的 CSS(2.1 KB),預設偏 Bootstrap 風 | complete 版 17.9 KB,base 版 14.9 KB | 2.7.0(2026-11-07),Apache-2.0([npm](https://www.npmjs.com/package/tom-select)) | tom-select.js.org |
| Choices.js | vanilla | 是 | 原始碼裡有 combobox、listbox、`aria-activedescendant` | 自訂下拉 | 要覆寫 | 20.9 KB | 11.2.4(2026-08-23),MIT([npm](https://www.npmjs.com/package/choices.js)) | — |
| **Web Awesome** `wa-select` / `wa-combobox` | Web component(Shadow DOM) | 是(CDN 或自架) | 文件說 combobox 遵循 APG,但頁面沒列鍵盤操作([select](https://webawesome.com/docs/components/select)、[combobox](https://webawesome.com/docs/components/combobox)) | 未查到 | **只能透過** 3 個 CSS custom property 和 `::part()`。要對接我們的 token 得做一層映射 | 會連帶載入 `wa-popup`、`wa-icon`、`wa-tag` 等 | 3.15.0(2026-11-17),Free 版 MIT。**`wa-combobox` 屬於 Pro(付費)**,3.1 起提供([releases](https://github.com/shoelace-style/webawesome/releases)) | webawesome.com |
| Shoelace | Web component | 是 | — | — | ::part | — | **已停止維護**:最後一版 2.20.1(2025-03-11),官方要求改用 Web Awesome([Font Awesome blog](https://blog.fontawesome.com/how-does-web-awesome-stack-up-against-shoelace/)) | — |
| Material Web | Web component | 是 | 好 | — | Material 3 外觀,很難調成交易風 | — | **維護模式**,沒有排定新工作([GitHub 討論](https://github.com/material-components/material-web/discussions/5642));2.5.0(2026-07-15) | material-web.dev |
| Carbon Web Components `cds-dropdown`、`cds-combo-box` | Web component | **是**:CDN 可以一個元件一支 `type=module` script([Carbon 文件](https://carbondesignsystem.com/developing/frameworks/web-components/)) | Carbon 的 a11y 標準 | — | 要用 Carbon token 或 `::part`。另外 Carbon 的字體就是 **IBM Plex**,跟我們一樣 | 未量 | 2.69.0(2026-12-02),Apache-2.0,維護很活躍([npm](https://www.npmjs.com/package/@carbon/web-components)) | — |
| Spectrum Web Components `sp-picker` | Web component | 部分(以 npm 為主) | 好 | **手機上預設用 tray**,可加 `force-popover` 改成浮層([action-menu 文件](https://opensource.adobe.com/spectrum-web-components/components/action-menu/))。但 README 說**目前還沒完整支援行動瀏覽器**([tray README](https://cdn.jsdelivr.net/npm/@spectrum-web-components/tray@1.12.1/README.md)) | Spectrum token | — | picker 1.12.6(2026-11-09)([npm](https://www.npmjs.com/package/@spectrum-web-components/picker)) | — |
| Shopify Polaris web components `s-select` | Web component | **否**:只給 Shopify App Home 用,要搭配 App Bridge 和 API key,從 Shopify CDN 載入([Shopify](https://shopify.dev/docs/api/app-home/latest/web-components)) | — | — | — | — | 2025-10 起穩定([changelog](https://shopify.dev/changelog/polaris-unified-web-components-are-now-stable)) | — |
| Fluent UI Web Components v3 | Web component | 是(unpkg module)([MS Learn](https://learn.microsoft.com/fluent-ui/web-components/)) | 好 | — | Fluent token,Office 外觀 | — | 3.2.5(2026-11-26),MIT([npm](https://www.npmjs.com/package/@fluentui/web-components)) | — |
| Zag.js `@zag-js/select` + `@zag-js/vanilla` | Headless 狀態機 | 部分:要 ESM 加 import map 或 esm CDN。官方 select 文件只有 React/Vue/Solid/Svelte 範例,vanilla 只有 adapter([Zag README](https://raw.githubusercontent.com/chakra-ui/zag/main/README.md)) | 很好(Ark UI 和 Chakra v3 的底層) | — | 完全可以(headless) | — | 1.49.0(2026-11-22),MIT([npm](https://www.npmjs.com/package/@zag-js/select)) | zagjs.com |
| Radix Primitives | React headless | **否** | 很好 | — | — | — | radix-ui 1.8.2(2026-12-04),WorkOS 維護([releases](https://www.radix-ui.com/primitives/docs/overview/releases)) | — |
| Base UI | React headless | **否** | 很好,v1 有 35 個元件([InfoQ](https://www.infoq.com/news/2026/02/baseui-v1-accessible)) | — | — | — | 1.9.0(2026-10-09),MIT([npm](https://www.npmjs.com/package/@base-ui/react)) | base-ui.com |
| React Aria Components | React headless | **否** | 業界標竿,支援 30 多種語言的 i18n([react-aria](https://react-aria.adobe.com/)) | — | — | — | 1.23.0(2026-12-02)([npm](https://www.npmjs.com/package/react-aria-components)) | — |
| Ark UI | React/Vue/Solid/Svelte headless | 否 | 很好 | — | — | — | 5.40.1(2026-11-23)([npm](https://www.npmjs.com/package/@ark-ui/react)) | — |
| Headless UI | React/Vue headless | 否 | 好 | — | — | — | 2.2.10(2026-04-07),發版節奏變慢([npm](https://www.npmjs.com/package/@headlessui/react)) | — |
| Melt | Svelte headless | 否 | — | — | — | — | melt 0.44.0(2026-01-04);舊的 `@melt-ui/svelte` 停在 2025-03([npm](https://www.npmjs.com/package/melt)) | — |

### 1.3 select 的結論

- **一般 select(13 個)**:用原生可自訂 select 就夠了。它保留表單語意和鍵盤操作,而且零依賴。
- **標的選單(3 處:`#chart-symbol`、journal_new/edit、validate_form 的 `#symbol`)**:需要搜尋和分組,原生 select 做不到(base-select 沒有 filter)。建議**自己寫 combobox**,直接把 `partials.html` 裡 ⌘K 的搜尋和排序邏輯搬過來,因為我們已經有一個鍵盤優先的清單。如果不想自己寫,次佳選擇是**只拿 Basecoat select.js 的行為(3.1 KB)**,CSS 自己寫;或者用 Tom Select(17.9 KB,最成熟,但要重新設計外觀)。
- Web component 設計系統對我們來說都太重,而且 token 系統會跟我們的打架。只有 Carbon 值得留意,因為字體一樣是 IBM Plex,但它的外觀很「IBM」。

---

## 2. 整體 UI 設計系統調查

| 系統 | 外觀與手感 | 誰在用 | 跟我們架構的適配 | 可以借什麼(就算不採用) |
|---|---|---|---|---|
| **shadcn/ui** | 中性灰、1px 邊、極淡陰影、圓角變數化。2026 年有 8 種 style(Luma / Sera / Rhea 等) | 生態很大。2026-07 起新專案預設用 **Base UI**,Radix 仍完整支援([changelog](https://ui.shadcn.com/docs/changelog/2026-07-base-ui-default)),同月加入 **React Aria** 當第三種 base([changelog](https://ui.shadcn.com/docs/changelog/2026-07-react-aria))。CLI 4.24.1(2026-12-04) | **否**(React,複製程式碼的模式) | token 命名語意(background / foreground / muted / accent / ring / input)。要 vanilla 版的話,**Basecoat** 就是 shadcn 外觀的純 HTML 移植([GitHub](https://github.com/hunvreus/basecoat)) |
| **Radix Themes / Radix Colors** | 安靜、精準,以 12 階色階為核心 | WorkOS 維護。Themes 3.3.0(2026-01-31) | 否 | **12 階色彩語意**:1 到 2 是 app 底色,3 到 5 是元件底色(一般、hover、按下),6 到 8 是邊框(8 用於 hover 和 focus),9 到 10 是實色填滿,11 到 12 是文字([Radix Colors](https://www.radix-ui.com/colors/docs/palette-composition/understanding-the-scale))。**這是我們最缺的東西**,見第 4 節第 1 項 |
| **Geist**(Vercel) | 高對比、黑白為主、Geist Sans/Mono 字體 | Vercel 自家產品。元件以 `@vercel/geistcn` 發布([Geist](https://vercel.com/geist/introduction)) | 否(React) | **10 個色階,每階 100 到 1000**:100 到 300 是背景(預設、hover、按下),400 到 600 是邊框(預設、hover、按下),700 到 800 是高對比背景,900 到 1000 是文字。另外分出 `gray` 和 `gray-alpha`,只有疊在別的東西上(陰影、遮罩)才用 alpha([Geist Colors](https://vercel.com/geist/colors))。vercel.com 首頁 CSS 有 15 處 `tabular-nums`(實測) |
| **Base UI** | 不帶樣式 | shadcn 預設 base | 否 | — |
| **Mantine** | 完整的 React 套件,偏 SaaS 後台 | 9.9.0(2026-12-04)([npm](https://www.npmjs.com/package/@mantine/core)) | 否 | — |
| **HeroUI v3**(原 NextUI) | 圓潤、偏消費級 | 2026-03 穩定版,改用 React Aria 加 Tailwind v4,動畫改用 CSS,不再用 Framer Motion([InfoQ](https://infoq.com/news/2026/07/heroui-v3-rewrite)、[releases](https://heroui.com/docs/react/releases))。3.2.8 | 否 | 「動畫改用純 CSS」這個方向跟我們一致 |
| **Chakra v3 / Park UI** | Ark UI 加 Panda CSS | Park UI 2025-11 併入 Chakra 組織([Park UI blog](https://park-ui.com/blog/park-ui-joins-the-chakra-ui-organization))。Chakra 3.38.0 | 否 | — |
| **Ant Design v6** | 企業後台,密度高 | Ant Group。v6(2025-11)預設改用純 CSS Variables,要求 React 18 以上([migration](https://ant.design/docs/react/migration-v6)、[發布文](https://dev.to/zombiej/ant-design-60-is-released-bfa))。6.7.2(2026-11-23) | 否 | 你以前用過,但它的外觀就是「後台」,不是精緻交易介面要的。不建議回去 |
| **MUI / Joy UI** | Material | Material UI 9.6.0。**Joy UI 已暫停開發**,官方建議新專案改用 Material UI([MUI 2026 roadmap](https://mui.com/blog/2026-and-beyond/)) | 否 | — |
| **daisyUI 5** | Tailwind 元件 class | CDN 版約 34 KB([daisyUI CDN](https://daisyui.com/docs/cdn/))。5.8.3 | 部分:要用 Tailwind 的 class 詞彙,跟我們的 `.ui-*` 衝突 | 主題變數的命名方式 |
| **Tailwind Plus / Catalyst** | 精緻、克制 | 單買 $149,一次付費,React 加 Headless UI,下載 ZIP([Catalyst 公告](https://tailwindcss.com/blog/introducing-catalyst)、[Plus](https://tailwindcss.com/plus))。價格只用搜尋結果確認 | 否 | — |
| **Primer**(GitHub) | 中性、密度適中 | GitHub。`@primer/css` 22.3.3(2026-10-29)仍在發布,token 在 `@primer/primitives` 11.10.0([npm](https://www.npmjs.com/package/@primer/css)) | **部分**:Primer CSS 是純 CSS | ActionList、ActionMenu、SelectPanel 的互動模式(帶搜尋的選單面板)可以參考([primer.style](https://primer.style)) |
| **Polaris**(Shopify) | 商家後台 | Shopify,只能用在 Shopify app 裡([Shopify](https://shopify.dev/docs/api/app-home/latest/web-components)) | 否 | — |
| **Carbon**(IBM) | 方正、資料密集,IBM Plex | IBM。`@carbon/styles` 1.121.0、WC 2.69.0,都是 2026-12-02([npm](https://www.npmjs.com/package/@carbon/web-components)) | 部分(WC 走 CDN) | **字體跟我們相同**,它的 type scale 和資料表密度可以直接參考([carbondesignsystem.com](https://carbondesignsystem.com)) |
| **Atlassian DS** | Jira 風 | Atlassian。`@atlaskit/select` 23.3.5,只有 React([atlassian.design](https://atlassian.design)) | 否 | — |
| **Fluent 2** | Microsoft 365 | WC 3.2.5、React v9 9.75.3([MS Learn](https://learn.microsoft.com/fluent-ui/web-components/)) | 部分 | — |
| **Coinbase CDS** | 金融 App,乾淨 | Coinbase,2025-10 開源([Coinbase blog](https://coinbase.com/blog/Coinbase-has-open-sourced-its-design-system))。React 和 React Native | 否 | **只有兩層陰影**(`elevation1`:0 8px 12px、12% gray;`elevation2`:0 8px 24px)。邊框分 `bgLine` 和 `bgLineHeavy` 兩階。8px 間距基準。色階 0 到 100,light 和 dark 反轉([CDS theming](https://cds.coinbase.com/getting-started/theming/))。它的 Select / Combobox 還在 Alpha |
| **Linear** | 業界公認的「精緻」標竿 | 2026-03 改版:灰色從冷藍調往**暖、低飽和**移;**拿掉沒有理由存在的邊框和分隔線**,剩下的對比更柔;側欄調暗幾階,讓主內容優先([Linear](https://linear.app/now/behind-the-latest-design-refresh))。2024 版重做主題系統,改用 LCH([Linear](https://linear.app/now/how-we-redesigned-the-linear-ui)) | — | 它的行銷站 CSS(實測,不一定等於 App):Inter Variable 加 `"cv01","ss03"`;`--speed-highlightFadeIn: 0s` 和 `--speed-highlightFadeOut: .15s`(**hover 立即亮、0.15 秒退**);`--speed-quickTransition: .1s`;陰影只有 `--shadow-low` 和 `--shadow-high` 兩階;浮層用 `backdrop-filter: saturate(1.8) blur(20px)` |
| Open Props | 純 CSS 變數庫 | 1.7.23(2026-01-31)([npm](https://www.npmjs.com/package/open-props)) | **是** | easing 和 shadow 的預設值可以抄幾個,不必整包引入 |

**小結**:這些「看起來精緻」的系統,共通點是**色階有足夠步數**(背景、hover、按下、邊框、邊框 hover、邊框強調各自獨立)、**陰影只有一到兩階**、**動畫很快而且一致**、**邊框少而輕**。這些都是 token 層的事,用我們現有的 `:root` 加上去就好,不需要任何套件。

---

## 3. 交易介面標竿

以下數字來自 2026-12-06 實際下載各站 CSS 的量測。注意:這些站多數樣式寫在 JS bundle 裡(CSS-in-JS),所以只量得到部分樣式。

### Hyperliquid(`app.hyperliquid.xyz`)
量的是 `/assets/config-*.css` 和 `/assets/index-*.css`。
- **字級**:56 個 font-size 宣告裡有 **40 個是 12px**,其次是 13px(7 個)和 11px(3 個)。下單介面的主力字級是 12px,我們的 `--fs-base` 是 13px。
- **數字**:有 `tabular-nums`。字體是自家的 `OurFont`,退路是 Inter。
- **色彩 token**:`--hl-surface:#0f1a1f`;`--hl-surface-inset:#273035` 同時拿來當 `--hl-border`,也就是**凹陷底色和邊框用同一個值**;`--hl-divider:#ffffff0f`,約 6% 白的髮絲分隔線;`--hl-text-muted:#9aa3a4`;`--hl-text-faint` 是 muted 加 55% alpha;accent 是 `#97fce4`。
- **Focus**:`--hl-input-focus:#9aa3a4`。輸入框 focus 時**邊框變成 muted 灰色,不是藍色光暈**。
- **動作**:`transition: color .12s` 和 `border-color .12s` 是主流。
- **圓角**:4px 最多,其次 8、5、3px。

### TradingView
量的是 chart 頁的 19 支 CSS bundle,約 279 KB。
- **字體**:`-apple-system, BlinkMacSystemFont, Trebuchet MS, Roboto, Ubuntu, sans-serif`,也就是系統字。
- **數字**:`font-feature-settings: "tnum" on, "lnum" on` 出現 12 次。
- **元件 token**:`--ui-lib-*`,例如 `--ui-lib-light-button-default-color-bg/-border/-content`,字級 token 在 12 到 16px。
- **動作**:`transition-duration: 60ms`,非常快。互動回饋幾乎是即時的。
- **控制項高度**:28、34、40px 最常見,跟我們的 28/34/36 幾乎一樣。**尺寸已經不是我們的問題。**
- **圓角**:4、8、12px。
- Charting Library 把 dropdown 和 popup 的底色都做成 CSS 變數(`--tv-color-platform-background`、`--tv-color-popup-background`)([UI map](https://tradingview.com/charting-library-docs/ui-map/))。

### Bybit(`bybit.com/trade/usdt/BTCUSDT`)
- 字體是 **IBM Plex Sans**,跟我們一樣:`"IBM Plex Sans",-apple-system,BlinkMacSystemFont,Roboto,Arial`。**字體也不是我們「陽春」的原因。**

### Coinbase Advanced
- 2026-06 的「System Update」改版改成模組化介面,有 20 多個可拖拉 widget,圖表用 TradingView([Crypto Briefing](https://cryptobriefing.com/coinbase-advanced-modular-interface-design/))。設計 token 見第 2 節的 CDS。

### Robinhood Legend
- 2024-10 推出,瀏覽器上的桌面交易平台,版面完全可自訂([Robinhood](https://robinhood.com/us/en/newsroom/the-legend-awakens))。這次查不到它的字體或控制項規格。

### Binance
- 網站擋了自動抓取(回 HTTP 202、內容是空的),**這次無法查證**它的 CSS。

### 交易介面的共通做法(歸納)
1. **字小但很清楚**:12 到 13px 為主,靠字重(500/600)和顏色(text / muted / faint 三階)分層,不靠字級。
2. **三階文字色**:primary、muted、faint(muted 再降 alpha)。我們現在只有 `--text` 和 `--text-dim` 兩階。
3. **髮絲分隔線**用 5% 到 8% 的白;**邊框和凹陷底色共用一個 token**。
4. **focus 很克制**:邊框提亮,不加大光暈。藍環只給鍵盤操作。
5. **動作非常快**:60 到 120ms,只動 color 和 border-color,不動 layout。
6. **數字一律等寬**,價格欄靠右對齊。
7. **小選項用 segmented**(Market/Limit、Cross/Isolated、時間週期),真正有很多選項才用下拉。

---

## 4. 「陽春 vs 精緻」細節清單

每一項都對應到我們的 class。行號是 2026-12-06 的 `cmd/web/static/style.css`。

| # | 陽春的現況 | 精緻的做法 | 套用位置 |
|---|---|---|---|
| 1 | **灰階只有 `--border` 一階**。hover 邊框是臨時寫的 `rgba(var(--text-dim-rgb), .6)`(L5064),沒有「按下」和「強調」 | 照 Radix(6/7/8)或 Geist(400/500/600)補成一組:`--border`、`--border-hover`、`--border-strong`,再加 `--surface-hover`、`--surface-active` | `.chart-select:hover`、`.ui-f select:hover`、`.ui-seg`、`.ui-choice`、`.layer-chip`、`.dt tr:hover` |
| 2 | **浮層陰影寫死,而且每處不同**:`.layer-menu` 是 `0 8px 24px rgba(0,0,0,.55)`(L713),`.modal.quick-modal` 是 `0 12px 40px rgba(0,0,0,.55)`,`.cmdk` 用 `--shadow-2` | 只留兩階:`--shadow-pop`(選單、picker)和 `--shadow-modal`。`--shadow-pop` 寫成「1px ring 加柔和的投影」,例如 `0 0 0 1px var(--border), 0 8px 24px -6px rgba(0,0,0,.5)`,淺色主題另外給值 | `.layer-menu`、`::picker(select)`、`.cmdk`、`.modal.quick-modal`、copilot 面板 |
| 3 | **圓角 125 處寫死 px,共 10 種值**:4px 37 次、6px 36 次、3px 19 次、8px 10 次、5px 7 次、2px 6 次…;用 `var(--r-*)` 的只有 80 處 | 補 `--r-xs: 4px`(tag、kbd)和 `--r-inner: 6px`。遵守**巢狀圓角規則:內層 = 外層 − padding**。`.ui-seg` 外層 8、padding 2、內層 6,這個已經做對了,其他地方照做 | `.layer-menu`(6px)和它的 menu item、`.ui-tag`、`.ui-side`、`.chart-tf-pills .tf-pill`(4px) |
| 4 | **淺色主題下看不到的 14 處白色半透明**:例如 `.layer-menu-hint` `rgba(255,255,255,.06)`(L685)、`.layer-menu-count` `.10`(L701)、`.chart-ticker-item` 的底色和 hover(L3164 到 3168)。另有 17 處 `rgba(0,0,0,…)`。這些 class 用 grep 沒找到淺色主題的覆寫 | 一律改用 `--wash-dim` 和 `--row-hover`。它們是用 `--text-dim-rgb` 算的,兩個主題都看得到 | 上述各行 |
| 5 | **動畫時間不一**:`0.12s`、`100ms`、`0.15s`、`160ms`、`180ms`、`140ms`、`0.3s`… 共 9 種 | `--t-instant: 60ms`(TradingView)、`--t-fast: 120ms`(已有)、`--t-base: 160ms`,加 `--ease-out: cubic-bezier(.25,.46,.45,.94)` | 全站 `transition` |
| 6 | **hover 進出速度一樣** | **立即亮、慢慢退**(Linear 的 `highlightFadeIn: 0s` / `highlightFadeOut: .15s`)。寫法:預設狀態 `transition: background .15s`,`:hover` 設 `transition-duration: 0s`。滑過清單時會有「跟手」的感覺 | `.cmdk-item`、`.layer-chip-menuitem`、`option`、`.dt tbody tr`、`.chart-ticker-item` |
| 7 | **`.ui-btn` 的 hover 是 `filter: brightness(1.08)`** | 用明確的 hover 色 token(Geist 700→800 那種「高對比底色 / hover」)。`filter` 會讓文字和邊框一起變亮,看起來就是廉價感的來源 | `.ui-btn:hover`、`.ui-btn:active` |
| 8 | **輸入框 focus 是藍邊加 3px `--wash-blue` 光暈**(L4356),跟按鈕的藍環同一個語言 | 交易站的做法:**focus 只把邊框提亮到 `--border-strong` 或 muted 文字色,加 1px 內環**,藍色雙環只留給鍵盤 `:focus-visible`。稽核 B-2 已經把 ring 和 field 分開,這一步只是再收斂一點 | `.ui-f input/select/textarea:focus`、`.quick-row textarea:focus`、`.partial-row input:focus` |
| 9 | **select 清單是 OS 畫的** | `appearance: base-select`,寫法見下面的範例:選項列 30 到 32px、外框 padding 4px、列圓角 `--r-inner`、勾號放右邊用 `--blue`、鍵盤高亮用 `--wash-blue`、選中的列字重 600 | 16 個 select |
| 10 | **三選一的小 select** | 改成 segmented,我們已經有 `.ui-seg` 和 `.ui-choice` | `#fit-tf`(1h/2h/4h)→ `.ui-seg`;`#atf-side`(全部/多/空)→ `.ui-choice`。`#chart-tz-select`(6 個)和結果選單(7 到 8 個)保留下拉 |
| 11 | **選項只有文字** | base-select 的 option 可以放內容:結果選單的 `tp2` 加綠點、`stop` 和 `liquidated` 加紅點、`no-fill` 用灰色;標的選項加資產類別 `.ui-tag`。不支援的瀏覽器只會顯示文字,所以文字本身要完整 | `journal_close.html:79`、`journal_edit.html:105`、`chart.html:31` |
| 12 | **浮層出現沒有動畫**,直接 `display` 切換 | `@starting-style` 加 `transition: opacity, transform, overlay allow-discrete, display allow-discrete`,120ms,從 `translateY(-4px) scale(.98)` 進場。加上 `prefers-reduced-motion` 時關閉 | `.layer-menu`、`::picker(select)`、`.cmdk`、`.modal-backdrop` |
| 13 | **浮層是實色底** | 可選:浮層底色用 92% 到 96% 不透明的 surface,加 `backdrop-filter: blur(16px) saturate(1.5)`,參考 Linear 的 blur(20px) saturate(1.8)。**只用在選單和 cmdk,不要用在圖表上方的大面積元素**,避免 lightweight-charts 重繪變慢 | `.layer-menu`、`.cmdk` |
| 14 | **文字只有兩階**:`--text` 和 `--text-dim` | 加 `--text-faint`(muted 再降 alpha),給 placeholder、單位、次要時間戳 | `.ui-sub`、`.updated`、`.cmdk-h`、`input::placeholder`(L5073 已經用 .65 alpha) |
| 15 | **數字字型** | 已經實測過:我們內建的 IBM Plex Sans 子集,0 到 9 的 advance width **全部是 600**,所以**預設就是等寬數字**,`tabular-nums` 加不加都一樣。它的 GSUB 只有 `ccmp/dnom/frac/liga/numr`,**沒有 `tnum`、`zero`、`ss0x`**;JetBrains Mono 子集只有 `calt/ccmp/frac/locl`。想要斜線零或替代字形,得**重新 subset 字型**,保留 `zero` 和 `ss03`。單純加 CSS 沒用 | `.ui-num`、`.ui-big`、`.ui-hero`、`.dt td.num` |
| 16 | **選單項目沒有群組標題和分隔線** | 群組標題 11px、`--text-dim`、字重 500,視情況加 letter-spacing;群組間用 1px `--border` 分隔,上下各留 4px | `.layer-menu`(Overlays/Oscillators/Events)、標的 combobox 的資產類別、copilot 模型選單(依 provider 分組) |
| 17 | **捲軸用預設樣式** | `scrollbar-width: thin; scrollbar-color: var(--border-strong) transparent;` | `.cmdk-list`、`::picker(select)`、`.dt-scroll`、copilot 對話 |
| 18 | `<kbd>` 樣式只出現在 ⌘K | 共用一個 `.ui-kbd`:mono 字、11px、`--r-xs`、1px 邊、底部 inset 陰影 | `partials.html:79` 和日後的選單快捷鍵 |

### base-select 範例(示意,不是要直接貼的程式碼)

```css
@supports (appearance: base-select) {
  @media (pointer: fine) {                       /* 第一階段:只在桌面啟用,手機保留 iOS 原生滾輪 */
    .chart-select, .chart-tz-select, .ui-f select, .ops-field select, .fit-controls select,
    :is(.chart-select, .chart-tz-select, .ui-f select, .ops-field select, .fit-controls select)::picker(select) {
      appearance: base-select;
    }
    /* 現在的 chevron 是 background-image,要拿掉一個,否則會出現兩個箭頭 */
    :is(.chart-select, .ui-f select /* … */)::picker-icon { display: none; }

    ::picker(select) {
      background: var(--surface); border: 1px solid var(--border);
      border-radius: var(--r-md); padding: 4px; margin-block: 4px;
      box-shadow: var(--shadow-pop);
      opacity: 0; transform: translateY(-4px) scale(.98);
      transition: opacity var(--t-fast), transform var(--t-fast),
                  overlay var(--t-fast) allow-discrete, display var(--t-fast) allow-discrete;
    }
    select:open::picker(select) { opacity: 1; transform: none; }
    @starting-style { select:open::picker(select) { opacity: 0; transform: translateY(-4px) scale(.98); } }

    select option {
      display: flex; align-items: center; gap: 8px;
      min-height: 30px; padding: 0 10px; border-radius: var(--r-inner);
      transition: background .15s;                 /* 慢慢退 */
    }
    select option:is(:hover, :focus-visible) { background: var(--wash-blue); transition-duration: 0s; } /* 立即亮 */
    select option:checked { font-weight: 600; }
    select option::checkmark { order: 1; margin-left: auto; color: var(--blue); }
  }
}
```

注意事項:base-select 不再依最長選項決定寬度,所以 `.chart-select` 要給固定寬度。現有的 `select option { background: var(--surface) }`(L5071)可以保留給沒啟用的瀏覽器。iOS 輸入框 16px 的規則(L5094)不受影響。

---

## 5. 建議路線

### Phase 0:token 層(0.5 天)
- 在 `:root` 和 `[data-theme="light"]` 補上:`--border-hover`、`--border-strong`、`--surface-hover`、`--surface-active`、`--text-faint`、`--shadow-pop`、`--shadow-modal`、`--r-xs`、`--r-inner`、`--t-instant`、`--t-base`、`--ease-out`。
- 把第 4 節第 4 項的 14 處白色半透明換成 token(順便修好淺色主題)。
- 驗收:兩個主題、桌面和手機各截一張圖,前後對照。

### Phase 1:select(1 天)
- 16 個 select 套用 base-select 範例,只在 `(pointer: fine)` 生效。
- `#fit-tf` 改成 `.ui-seg`,`#atf-side` 改成 `.ui-choice`。
- 結果選單加彩色圓點(base-select 的 rich option)。
- 驗收:macOS Chrome、macOS Safari 27、iOS Safari(確認還是原生滾輪)、Firefox(確認退回現狀)。
- 進階(可選):如果 iOS 27 上試用網頁繪製的清單覺得比滾輪好,再把 media query 放寬。

### Phase 2:標的 combobox,也就是 E1(2 到 3 天)
- 結構:觸發 `<button>`,加 `popover` 面板,面板裡是 `<input role="combobox">` 和 `<ul role="listbox">`,依資產類別分 `role="group"`。**原生 `<select name="symbol">` 保留在 template 裡**,server 照常輸出 option;JS 讀 option 建清單,選取時回寫 select 並觸發 `change`。這樣既有的 `chart.html:1092` 的 `symSel` 監聽、表單送出、沒有 JS 的情況全部不受影響。
- 定位:`anchor-name` 加 `position-anchor` 加 `position-area: block-end span-inline-end`,以及 `position-try-fallbacks: flip-block`。用 `@supports not (anchor-name: --a)` 和 `max-width: 640px` 時改成固定在底部的 sheet,沿用 `.layer-menu` 手機版那段 CSS。
- 搜尋和排序邏輯從 `partials.html` 的 cmdk 抽出來共用(之後 cmdk 和 combobox 共用同一個 `.ui-menu-item`)。
- 鍵盤照 ARIA APG combobox 模式:上下鍵、Home/End、Enter、Esc、Tab 關閉,`aria-activedescendant` 指到目前高亮的項目。
- 後續可以套到 copilot 的模型選單(`partials.html:160`)和 `#ops-ai-model`。

### Phase 3:全站打磨(2 到 3 天)
- `.layer-menu`、`.cmdk`、`.modal.quick-modal`、copilot 面板統一用 `--shadow-pop` / `--shadow-modal`、`--r-*`,加上 `@starting-style` 進場。
- 所有清單類 hover 改成「立即亮、慢慢退」。`.ui-btn` hover 改用色 token。
- 收斂輸入框 focus(第 4 節第 8 項)。
- 檢查是否要把 `--fs-base` 降到 12px(Hyperliquid 的密度)。**只在 /chart 側欄和表格試**,不要全站改。
- 想要斜線零的話,重新 subset JetBrains Mono,保留 `zero`。

### 明確不要做的事
1. **不要改寫成 React 或 shadcn/ui。** 這會丟掉 go:embed 單一 binary、不需要 build 的部署方式,19 個 template 和約 5,200 行 CSS 全部要重寫。shadcn 好看的地方是 token 和間距,第 2 和第 4 節已經全部抽出來了,用 CSS 就做得到。Radix、Base UI、React Aria、Ark、Headless UI 也一樣,它們都是 React(或其他框架)專用。
2. **不要整套導入 web component 設計系統**(Web Awesome、Carbon、Fluent、Spectrum)。原因有幾個:Shadow DOM 只能用 `::part` 和少數變數上色,等於多了第二套跟我們競爭的 token;要處理未定義前的閃爍(`:not(:defined)`);Web Awesome 的 combobox 要付費;Spectrum 的 README 自己說行動版沒有完整支援;Material Web 在維護模式;Shoelace 已經停止維護。
3. **不要引入依賴 Tailwind 的套件**(daisyUI、Basecoat 的 CSS)。它們的 class 詞彙會跟 `.ui-*` 衝突,CSS 有 30 KB(gzip)以上,而且要 purge 就得有 build。最多只拿 Basecoat 3 KB 的 select.js 行為來用。
4. **不要載入 anchor positioning polyfill**(41 KB)。用 `@supports` 退回底部 sheet 就好。
5. **手機上不要直接全面啟用 base-select**:會失去 iOS 原生滾輪(Chrome 官方的注意事項),先在桌面驗證。
6. **不要回到 Ant Design。** v6 只支援 React,而且外觀就是企業後台,不是你要的那種精緻。
7. **不要在圖表上方的大面積元素用毛玻璃或重陰影。** 只用在小浮層。
8. 不要為了「看起來高級」加更多字體:Bybit 用的就是同一套 IBM Plex Sans,字體不是問題。

---

## 6. 無法查證或要留意的地方

- **Binance**:網站擋了自動抓取(HTTP 202、內容是空的),沒有實際的 CSS 數據。
- **Robinhood Legend**:查不到字體或控制項規格。
- **Linear**:量到的是 `linear.app` 行銷站的 CSS(`static.linear.app/web`),不一定等於 Linear App 本身。
- **Hyperliquid、TradingView**:只量到他們實際提供的 CSS 檔,大部分元件樣式可能寫在 JS bundle 裡。字級比例等數字只代表這些 CSS 檔。
- **Basecoat select**:鍵盤和 filter 是讀原始碼確認的,但它在手機上的行為文件沒寫,沒有實機測過。
- **Web Awesome `wa-select`**:文件沒有列出鍵盤操作和手機行為。
- 用 popovertarget 自動建立 anchor(implicit anchor)在 Safari 上的支援度沒有查到,所以範例一律寫明確的 `anchor-name`。
- **Catalyst** 的價格只用搜尋結果確認(官方頁面要登入)。
- caniuse 把 Chrome 和 Firefox 的 anchor positioning 標為 partial,但沒寫缺哪些子功能。實作 Phase 2 時要在兩個瀏覽器實測 `position-try-fallbacks`。

---

## 來源

**瀏覽器平台**
- https://caniuse.com/mdn-css_properties_appearance_base-select
- https://developer.chrome.com/docs/modern-web-guidance/guides/forms/branded-select-styling
- https://blakecrosley.com/blog/customizable-select-safari-27
- https://caniuse.com/css-anchor-positioning
- https://web.dev/blog/web-platform-01-2026
- https://web.dev/blog/popover-baseline
- https://developer.mozilla.org/docs/Web/API/Popover_API
- https://developer.mozilla.org/docs/Web/API/Invoker_Commands_API
- https://caniuse.com/wf-invoker-commands
- https://web.dev/blog/baseline-entry-animations
- https://www.macrumors.com/2026/06/08/ios-27-supports-iphone-11-newer/

**Select 和 combobox 套件**
- https://basecoatui.com/installation/
- https://basecoatui.com/components/select/
- https://github.com/hunvreus/basecoat
- https://www.npmjs.com/package/basecoat-css
- https://tom-select.js.org/
- https://www.npmjs.com/package/tom-select
- https://www.npmjs.com/package/choices.js
- https://webawesome.com/docs/components/select
- https://webawesome.com/docs/components/combobox
- https://github.com/shoelace-style/webawesome/releases
- https://blog.fontawesome.com/how-does-web-awesome-stack-up-against-shoelace/
- https://github.com/material-components/material-web/discussions/5642
- https://carbondesignsystem.com/developing/frameworks/web-components/
- https://www.npmjs.com/package/@carbon/web-components
- https://opensource.adobe.com/spectrum-web-components/components/action-menu/
- https://cdn.jsdelivr.net/npm/@spectrum-web-components/tray@1.12.1/README.md
- https://www.npmjs.com/package/@spectrum-web-components/picker
- https://shopify.dev/docs/api/app-home/latest/web-components
- https://shopify.dev/changelog/polaris-unified-web-components-are-now-stable
- https://learn.microsoft.com/fluent-ui/web-components/
- https://www.npmjs.com/package/@fluentui/web-components
- https://raw.githubusercontent.com/chakra-ui/zag/main/README.md
- https://www.npmjs.com/package/@zag-js/select
- https://www.radix-ui.com/primitives/docs/overview/releases
- https://www.infoq.com/news/2026/02/baseui-v1-accessible
- https://www.npmjs.com/package/@base-ui/react
- https://react-aria.adobe.com/
- https://www.npmjs.com/package/react-aria-components
- https://www.npmjs.com/package/@ark-ui/react
- https://www.npmjs.com/package/@headlessui/react
- https://www.npmjs.com/package/melt
- https://www.npmjs.com/package/@oddbird/css-anchor-positioning

**設計系統**
- https://ui.shadcn.com/docs/changelog/2026-07-base-ui-default
- https://ui.shadcn.com/docs/changelog/2026-07-react-aria
- https://www.radix-ui.com/colors/docs/palette-composition/understanding-the-scale
- https://vercel.com/geist/introduction
- https://vercel.com/geist/colors
- https://www.npmjs.com/package/@mantine/core
- https://infoq.com/news/2026/07/heroui-v3-rewrite
- https://heroui.com/docs/react/releases
- https://park-ui.com/blog/park-ui-joins-the-chakra-ui-organization
- https://ant.design/docs/react/migration-v6
- https://dev.to/zombiej/ant-design-60-is-released-bfa
- https://mui.com/blog/2026-and-beyond/
- https://daisyui.com/docs/cdn/
- https://tailwindcss.com/blog/introducing-catalyst
- https://tailwindcss.com/plus
- https://primer.style
- https://www.npmjs.com/package/@primer/css
- https://carbondesignsystem.com
- https://atlassian.design
- https://coinbase.com/blog/Coinbase-has-open-sourced-its-design-system
- https://cds.coinbase.com/getting-started/theming/
- https://linear.app/now/behind-the-latest-design-refresh
- https://linear.app/now/how-we-redesigned-the-linear-ui
- https://www.npmjs.com/package/open-props

**交易介面**(CSS 為 2026-12-06 實際抓取,檔名帶 hash,之後會變)
- https://app.hyperliquid.xyz/trade(`/assets/config-BeZCtq_i.css`、`/assets/index-C_VzKc-Z.css`)
- https://www.tradingview.com/chart/(static.tradingview.com/static/bundles/*.css)
- https://tradingview.com/charting-library-docs/ui-map/
- https://www.bybit.com/trade/usdt/BTCUSDT
- https://cryptobriefing.com/coinbase-advanced-modular-interface-design/
- https://robinhood.com/us/en/newsroom/the-legend-awakens
- https://linear.app(static.linear.app/web/_next/static/css/*.css)
- https://vercel.com(首頁 inline CSS)

**本 repo**
- `cmd/web/static/style.css`(tokens L18 到 104;Controls batch B 在 L5045 起;`.layer-menu` 在 L713;`.cmdk` 在 L3473;`.ui-seg`、`.ui-btn` 在 L4009 到 4019;`.ui-f` 在 L4347 到 4364)
- `cmd/web/templates/chart.html:31, 121, 494`、`journal_close.html:79`、`journal_edit.html:30, 105`、`journal_new.html:27`、`validate_form.html:25`、`autotrade.html:178-181`、`ops.html:54`、`partials.html:79, 160, 172-215`
- `cmd/web/static/fonts/*.woff2`(用 fontTools 檢查 GSUB 和數字寬度)
- `docs/ux_audit_2026-12-01.md`(B 節、E1)
