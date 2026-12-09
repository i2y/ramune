import React from "react";
import {
  RAMUNE_BLUE, RAMUNE_AQUA, RAMUNE_INK,
  useLang, tr,
  Marble, RamuneBottle, LangToggle, CodeBlock, sy, BubbleField,
} from "./shared.jsx";

const GITHUB_URL = "https://github.com/i2y/ramune";
const RELEASES_URL = `${GITHUB_URL}/releases`;

// The documentation sits under the landing page: docs/ in English, docs/ja/
// in Japanese (website/, published by .github/workflows/pages.yml).
function docsHref(lang, path = "") {
  return (lang === "ja" ? "docs/ja/" : "docs/") + path;
}

function smoothScrollTo(hash) {
  const el = typeof document !== "undefined" ? document.querySelector(hash) : null;
  if (el) el.scrollIntoView({ behavior: "smooth", block: "start" });
}

function NavLink({ href, children }) {
  const internal = href.startsWith("#");
  const external = /^https?:/.test(href);
  const onClick = internal
    ? (e) => { e.preventDefault(); smoothScrollTo(href); }
    : undefined;
  return (
    <a
      href={href}
      onClick={onClick}
      target={external ? "_blank" : undefined}
      rel={external ? "noopener" : undefined}
      style={{ color: "inherit", textDecoration: "none", cursor: "pointer" }}
    >{children}</a>
  );
}

function VariantB() {
  const { lang } = useLang();

  return (
    <div style={{
      width: "100%", minHeight: "100%",
      background: "#ffffff", color: RAMUNE_INK,
      fontFamily: "Inter, system-ui, sans-serif",
      position: "relative", overflow: "hidden",
    }}>
      <div style={{
        position: "absolute", top: 0, left: 0, right: 0, height: 640,
        background: `linear-gradient(180deg, #eef5ff 0%, #f7fbff 40%, transparent 100%)`,
        pointerEvents: "none",
      }}/>
      <div style={{
        position: "absolute", top: -180, right: -140, width: 620, height: 620,
        borderRadius: "50%",
        background: `radial-gradient(circle, ${RAMUNE_AQUA}22, transparent 70%)`,
        pointerEvents: "none",
      }}/>
      <div style={{ position: "absolute", top: 60, right: 80, width: 380, height: 500, pointerEvents: "none", opacity: .55 }}>
        <BubbleField count={18} blue={RAMUNE_AQUA}/>
      </div>

      {/* Nav */}
      <nav style={{
        position: "relative", zIndex: 10, padding: "22px 56px",
        display: "flex", alignItems: "center", gap: 24,
        borderBottom: "1px solid rgba(10,22,40,.06)",
      }}>
        <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
          <img src="assets/ramune.png" alt="Ramune logo" style={{ width: 32, height: 32, objectFit: "contain" }}/>
          <span style={{ fontSize: 18, fontWeight: 700, letterSpacing: "-.02em", fontFamily: "Inter Tight" }}>Ramune</span>
          <span style={{
            fontFamily: "JetBrains Mono, monospace", fontSize: 10.5,
            color: "rgba(10,22,40,.45)", marginLeft: 2,
            padding: "2px 6px", borderRadius: 4, background: "rgba(10,22,40,.04)",
          }}>JS/TS × Go</span>
        </div>
        <div style={{ flex: 1 }}/>
        <div style={{ display: "flex", gap: 24, fontSize: 13.5, fontWeight: 500, color: "rgba(10,22,40,.7)" }}>
          <NavLink href="#quickstart">CLI</NavLink>
          <NavLink href="#backends">{tr("Embed", "埋め込み")}</NavLink>
          <NavLink href="#hybrid">Hybrid</NavLink>
          <NavLink href={docsHref(lang, "cli/serve/")}>Workers</NavLink>
          <NavLink href={docsHref(lang)}>{tr("Docs", "ドキュメント")}</NavLink>
        </div>
        <LangToggle/>
        <a href={GITHUB_URL} target="_blank" rel="noopener" style={{
          padding: "7px 14px", borderRadius: 8, border: "1px solid rgba(10,22,40,.12)",
          background: "#fff", fontSize: 13, fontWeight: 600, cursor: "pointer",
          color: RAMUNE_INK, textDecoration: "none",
          display: "inline-flex", alignItems: "center",
        }}>GitHub ↗</a>
      </nav>

      {/* Hero */}
      <section style={{ position: "relative", zIndex: 2, padding: "64px 56px 56px", maxWidth: 1280, margin: "0 auto" }}>
        <img className="hero-gopher" src="assets/gopher.png"
          alt={tr("The Go gopher drinking a bottle of Ramune", "ラムネを飲む Go の gopher")}
          style={{
            position: "absolute", top: 36, right: 40, width: 300, height: 300,
            filter: "drop-shadow(0 18px 36px rgba(10,111,255,.28))",
            pointerEvents: "none",
          }}/>
        <a href="#quickstart" onClick={(e) => { e.preventDefault(); smoothScrollTo("#quickstart"); }} style={{
          display: "inline-flex", alignItems: "center", gap: 10,
          padding: "5px 12px",
          background: "#fff", border: `1px solid ${RAMUNE_BLUE}33`,
          borderRadius: 999, fontSize: 12, color: "rgba(10,22,40,.8)",
          marginBottom: 28, marginTop: 8, textDecoration: "none",
          boxShadow: `0 2px 10px -2px ${RAMUNE_BLUE}22`,
        }}>
          <span>{tr(
            "Embed in Go · Self-host Workers · One CLI",
            "Go に組み込む · セルフホスト Workers · CLI 1 本"
          )}</span>
          <span style={{ color: RAMUNE_BLUE }}>→</span>
        </a>

        <h1 style={{
          fontFamily: "Inter Tight, Inter, sans-serif",
          fontSize: 68, lineHeight: 1.02, letterSpacing: "-.035em",
          fontWeight: 600, margin: "0 0 20px", maxWidth: 820,
          textWrap: "balance",
        }}>
          {tr(
            "A JS/TS runtime with soundness-gated AOT native compilation.",
            "健全性が証明された型付き関数を AOT で native Go にコンパイルする JS/TS ランタイム。"
          )}
        </h1>
        <p style={{
          fontSize: 18, lineHeight: 1.55, color: "rgba(10,22,40,.65)",
          maxWidth: 720, margin: "0 0 32px", textWrap: "pretty",
        }}>
          {tr(
            "Two backends behind one API — pure-Go Ekuma by default, on every OS including Windows, or JSC+JIT on macOS/Linux. Embed in Go, or self-host Cloudflare Workers-style handlers on your own infrastructure.",
            "2 つのバックエンドを 1 つの API で。既定は純 Go の Ekuma で Windows を含むどの OS でも動き、macOS/Linux では JSC+JIT も選べる。Go に組み込むか、Cloudflare Workers 形式のハンドラを自前インフラでセルフホスト。"
          )}
        </p>

        <div style={{ display: "flex", alignItems: "center", gap: 14, marginBottom: 12 }}>
          <a href={docsHref(lang, "quickstart/")} style={{
            padding: "12px 20px", borderRadius: 10, border: "none",
            background: RAMUNE_INK, color: "#fff", fontSize: 14, fontWeight: 600,
            cursor: "pointer", display: "inline-flex", alignItems: "center", gap: 10,
            boxShadow: "0 8px 24px -10px rgba(10,22,40,.6)",
            textDecoration: "none",
          }}>
            <Marble size={18}/>
            {tr("Get started", "はじめる")}
          </a>
          <a href={docsHref(lang)} style={{
            padding: "12px 18px", borderRadius: 10, border: "1px solid rgba(10,22,40,.12)",
            background: "#fff", color: RAMUNE_INK, fontSize: 14, fontWeight: 600,
            cursor: "pointer", textDecoration: "none",
          }}>
            {tr("Read the docs", "ドキュメントを読む")}
          </a>
          <button onClick={() => smoothScrollTo("#bench")} style={{
            padding: "12px 18px", borderRadius: 10, border: "1px solid rgba(10,22,40,.12)",
            background: "#fff", color: RAMUNE_INK, fontSize: 14, fontWeight: 600,
            cursor: "pointer", fontFamily: "JetBrains Mono, monospace",
          }}>
            {tr("Benchmarks", "ベンチマーク")} ↓
          </button>
          <div style={{
            fontFamily: "JetBrains Mono, monospace", fontSize: 11.5,
            color: "rgba(10,22,40,.45)", marginLeft: 6,
          }}>MIT · Go 1.27+ · TypeScript 7.0 (tsgo) · macOS · Linux · Windows</div>
        </div>

        <div style={{
          display: "grid", gridTemplateColumns: "repeat(5, 1fr)", gap: 14,
          marginTop: 48,
        }}>
          {[
            { n: "01", t: tr("Run TS from CLI","CLIでTS実行"), d: tr("Download one binary from GitHub Releases → ramune run hello.ts. run · test · compile · check · fmt · lint · repl in one CLI, with --sandbox and --docker for untrusted code. Go toolchain optional.","GitHub Releases からバイナリを 1 つ落として ramune run hello.ts。run · test · compile · check · fmt · lint · repl が CLI 1 本に揃い、--sandbox / --docker で信頼できないコードも扱える。Go 環境は任意。"), h: "cli", href: docsHref(lang, "quickstart/") },
            { n: "02", t: tr("Sandbox & permissions","サンドボックスと権限"), d: tr("Layered: language-level deny-all + allow-lists on every backend, plus execution-time caps on Ekuma, the default backend. Docker is an optional extra layer.","多層: どのバックエンドでも言語層の deny-all + allow-list、既定の Ekuma なら実行時間の上限も追加。Docker は任意の追加層。"), h: "sandbox", href: docsHref(lang, "go/security/") },
            { n: "03", t: tr("Embed in Go","Go に埋め込む"), d: tr("Call any Go lib from JS. Same API on both backends, zero Cgo at build time.","GoライブラリをJSから呼出し、2バックエンド共通API、ビルド時Cgo不要。"), h: "embed", href: docsHref(lang, "go/embed/") },
            { n: "04", t: tr("Self-host Workers","Workersセルフホスト"), d: tr("export default { fetch }. Compile handler + runtime into a single Go binary; run on your VM, bare metal, or scratch container.","export default { fetch }。ハンドラとランタイムを 1 つの Go バイナリに、自分の VM / bare metal / scratch コンテナで実行。"), h: "workers", href: docsHref(lang, "cli/serve/") },
            { n: "05", t: tr("Terminal UI","ターミナルUI"), d: tr("Ramune.tui: Bubbletea + Lipgloss + glamour, authored in TSX. Elm-style init/update/view; components, block layout, chord keymap; runs locally or over SSH via wish.","Ramune.tui: Bubbletea + Lipgloss + glamour を TSX で記述。Elm 風 init/update/view、コンポーネント・ブロックレイアウト・和音キーマップ。ローカル実行と wish 経由 SSH 提供。"), h: "tui", href: docsHref(lang, "apps/tui/") },
          ].map((p) => {
            const isInternal = p.href.startsWith("#");
            return (
              <a key={p.n} id={p.h}
                href={p.href}
                onClick={isInternal ? (e) => { e.preventDefault(); smoothScrollTo(p.href); } : undefined}
                style={{
                  padding: "20px 22px 24px", borderRadius: 14,
                  border: "1px solid rgba(10,22,40,.08)", background: "#fff",
                  position: "relative", cursor: "pointer",
                  transition: "all .18s",
                  scrollMarginTop: 80,
                  display: "block", textDecoration: "none", color: "inherit",
                }}>
                <div style={{
                  display: "flex", justifyContent: "space-between", marginBottom: 16,
                  fontFamily: "JetBrains Mono, monospace", fontSize: 11,
                  color: "rgba(10,22,40,.4)",
                }}>
                  <span>{p.n}</span>
                  <span style={{ color: RAMUNE_BLUE }}>{isInternal ? "↓" : "↗"}</span>
                </div>
                <div style={{ fontSize: 16, fontWeight: 600, marginBottom: 8, letterSpacing: "-.01em" }}>{p.t}</div>
                <div style={{ fontSize: 13, lineHeight: 1.5, color: "rgba(10,22,40,.6)" }}>{p.d}</div>
              </a>
            );
          })}
        </div>
      </section>

      <QuickstartSection/>

      {/* Backend comparison table */}
      <section id="backends" style={{ padding: "40px 56px 40px", maxWidth: 1280, margin: "0 auto", scrollMarginTop: 80 }}>
        <SectionEyebrow num="II">{tr("Two backends, one API", "2 バックエンド / 1 API")}</SectionEyebrow>
        <h2 style={{
          fontFamily: "Inter Tight", fontSize: 40, letterSpacing: "-.025em",
          fontWeight: 600, margin: "10px 0 8px",
        }}>{tr("Pick your tradeoff at build time.", "ビルド時にトレードオフを選ぶ。")}</h2>
        <p style={{ fontSize: 15, color: "rgba(10,22,40,.6)", maxWidth: 720, margin: "0 0 22px" }}>
          {tr(
            "Handler code and Go interop stay identical. Ekuma is the default; the jsc build tag picks JavaScriptCore everywhere — install the CLI, compile a single-binary app, or embed the runtime in your own Go program.",
            "ハンドラコードとGoのinteropは変更なし。既定は Ekuma で、jsc ビルドタグがどの経路でも JavaScriptCore を選ぶ — CLI の install・単一バイナリコンパイル・自前 Go プログラムへの組み込み、どれでも同じ切替方法。"
          )}
        </p>
        <div style={{
          marginBottom: 32, padding: "16px 18px", borderRadius: 10,
          background: "#0B1B3A", color: "#cfe3ff",
          fontFamily: "JetBrains Mono, ui-monospace, monospace",
          fontSize: 12.5, lineHeight: 1.7,
          border: "1px solid rgba(255,255,255,.08)",
          boxShadow: "0 10px 30px -12px rgba(10,30,70,.35)",
        }}>
          <div style={{ color: "#5e7a9b", fontStyle: "italic" }}>{tr("# CLI install", "# CLI の install 時")}</div>
          <div>$ <span style={{ color: "#7ad9ff" }}>go install</span> <span style={{ color: "#ff7ab6" }}>-tags</span> jsc github.com/i2y/ramune/cmd/ramune@latest</div>
          <div style={{ marginTop: 8, color: "#5e7a9b", fontStyle: "italic" }}>{tr("# single-binary compile","# 単一バイナリコンパイル")}</div>
          <div>$ <span style={{ color: "#7ad9ff" }}>ramune</span> compile <span style={{ color: "#ff7ab6" }}>--tags</span> jsc <span style={{ color: "#ff7ab6" }}>-o</span> myapp app.ts</div>
          <div style={{ marginTop: 8, color: "#5e7a9b", fontStyle: "italic" }}>{tr("# embed in your Go program","# Go プログラムへの組み込み")}</div>
          <div>$ <span style={{ color: "#7ad9ff" }}>go build</span> <span style={{ color: "#ff7ab6" }}>-tags</span> jsc ./...</div>
        </div>
        <BackendTable/>
      </section>

      <HybridSection/>

      {/* Benchmark bars */}
      <section id="bench" style={{ padding: "40px 56px 80px", maxWidth: 1280, margin: "0 auto", scrollMarginTop: 80 }}>
        <SectionEyebrow num="IV">{tr("Performance", "パフォーマンス")}</SectionEyebrow>
        <h2 style={{
          fontFamily: "Inter Tight", fontSize: 40, letterSpacing: "-.025em",
          fontWeight: 600, margin: "10px 0 8px",
        }}>{tr("66× over goja on CPU. 59k req/s on multi-runtime pool.", "CPU で goja 比 66×。multi-runtime pool で 59k req/s。")}</h2>
        <p style={{ fontSize: 15, color: "rgba(10,22,40,.6)", maxWidth: 720, margin: "0 0 36px" }}>
          {tr(
            "Apple M4 Max. Fib(35) vs other Go-embedded JS runtimes, and RuntimePool req/s scaling of the JSC backend (-tags jsc) on a JSON handler (wrk -t4 -c100 -d10s). Reproduce with make bench-go.",
            "Apple M4 Max。Fib(35) の他 Go 組み込み JS ランタイム比較と、JSC バックエンド (-tags jsc) の JSON ハンドラでの RuntimePool req/s スケーリング (wrk -t4 -c100 -d10s)。make bench-go で再現可能。"
          )}
        </p>

        <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 48 }}>
          <BenchChart title={tr("Fibonacci(35) · ms, lower better", "Fibonacci(35) · ms, 低いほど良い")}
            bars={[
              { l: "Ramune JSC+JIT", v: 30, label: "30 ms", hi: true },
              { l: "Ramune Ekuma", v: 388, label: "388 ms" },
              { l: "goja", v: 2010, label: "2,010 ms" },
              { l: "otto", v: 23829, label: "23,829 ms" },
            ]} max={23829}/>
          <BenchChart title={tr("RuntimePool JSC · req/s, higher better","RuntimePool JSC · req/s, 高いほど良い")}
            bars={[
              { l: "1 worker", v: 44273, label: "44,273" },
              { l: "2 workers", v: 52624, label: "52,624" },
              { l: "3 workers", v: 56309, label: "56,309" },
              { l: "4 workers", v: 57674, label: "57,674" },
              { l: "5 workers", v: 58709, label: "58,709" },
              { l: "6 workers", v: 59420, label: "59,420", hi: true },
            ]} max={64000}/>
        </div>
        <p style={{ fontSize: 13, color: "rgba(10,22,40,.5)", maxWidth: 720, margin: "20px 0 0", lineHeight: 1.55 }}>
          {tr(
            "Pure-Go scaling story: Ekuma goes 14,833 → 46,062 req/s from 1 → 6 workers (3.11×), reaching 78% of JSC's throughput at 6 workers. JSC wins on absolute throughput; Ekuma wins on scaling factor and Windows/scratch-image portability.",
            "純 Go の Ekuma は 1→6 workers で 14,833 → 46,062 req/s (3.11×) までスケールし、6 workers で JSC の 78% に達する。絶対値は JSC、スケーリング係数と Windows/scratch イメージ対応は Ekuma。"
          )}
        </p>

        <div style={{ marginTop: 56, paddingTop: 32, borderTop: "1px solid rgba(10,22,40,.06)" }}>
          <div style={{
            fontSize: 11, fontFamily: "JetBrains Mono, monospace",
            color: RAMUNE_BLUE, fontWeight: 600, letterSpacing: ".08em",
            textTransform: "uppercase", marginBottom: 14,
          }}>{tr("Hybrid extraction · ramune compile --hybrid", "Hybrid 抽出 · ramune compile --hybrid")}</div>
          <BenchChart
            title={tr("fib(30) · ms, lower better (examples/hybrid/)", "fib(30) · ms, 低いほど良い (examples/hybrid/)")}
            bars={[
              { l: "Ekuma · JS-only", v: 34.2, label: "34.2 ms" },
              { l: "Ekuma · --hybrid", v: 2.2, label: "2.2 ms", hi: true, badge: "15.6×" },
              { l: "JSC+JIT · JS-only", v: 3.0, label: "3.0 ms" },
              { l: "JSC+JIT · --hybrid", v: 2.0, label: "2.0 ms", badge: "1.47×" },
            ]} max={35}
          />
          <p style={{ fontSize: 13, color: "rgba(10,22,40,.55)", maxWidth: 760, margin: "20px 0 0", lineHeight: 1.6 }}>
            {tr(
              "The picker proves semantic equivalence, not speed. On Ekuma (no JIT), recursion-heavy kernels like fib gain the most — 15.6× here. On JSC+JIT the JIT already specialises integer-typed JS aggressively, so the gains are narrower and hybrid is a targeted tool. On both backends some kernels regress: tight integer-modulo loops (countPrimes) and array-arg marshalling (sumSquares over a 1000-element array). Rule of thumb: extract recursive or control-flow-heavy kernels with primitive arguments; leave integer-modulo loops, array-arg APIs and tight methods on the JS floor. Run with --hybrid-report to see what got extracted and measure.",
              "picker は意味等価性を証明するだけで、速度は保証しない。Ekuma (JIT 無し) では fib のような再帰カーネルの効果が最も大きく、ここでは 15.6×。JSC+JIT では JIT が既に整数型付き JS を最適化しているので効果は小さく、hybrid はピンポイントで使う。どちらのバックエンドでも遅くなるカーネルがあり、整数 modulo 中心のタイトなループ (countPrimes) と、配列引数の marshal (1000 要素配列を渡す sumSquares) がその例。基本的には再帰や分岐の多いプリミティブ引数のカーネルを抽出し、整数 modulo のループ、配列引数 API、呼出頻度の高いメソッドは JS フロアに残す。--hybrid-report で抽出結果を確認して必ず計測する。"
            )}
          </p>

          <div style={{ marginTop: 36 }}>
            <BenchChart
              title={tr("Fibonacci(40) wall-clock vs Bun / Node — Apple M4 Max, hyperfine (bench/run.sh)", "Fibonacci(40) wall-clock vs Bun / Node — Apple M4 Max, hyperfine (bench/run.sh)")}
              bars={[
                { l: "node fib.js", v: 535, label: "535 ms" },
                { l: "bun run fib.js", v: 364, label: "364 ms" },
                { l: "compile (JS)", v: 358, label: "358 ms" },
                { l: "compile --hybrid", v: 243, label: "243 ms", hi: true, badge: "1.5×" },
              ]} max={550}
            />
            <p style={{ fontSize: 13, color: "rgba(10,22,40,.55)", maxWidth: 760, margin: "20px 0 0", lineHeight: 1.6 }}>
              {tr(
                "Wall-clock CLI bench against the Bun and Node binaries on the same source — fib(40) recursive numerics. ramune compile --hybrid lands at 243 ms vs 358 ms for the JS-only compile, 364 ms for Bun, 535 ms for Node. Compute-only (subtract ~16 ms binary startup): 227 ms vs 357 ms (Bun) and 519 ms (Node) — Bun's startup advantage from the Zig launcher fades once the workload dominates. The extracted Go is what the picker emits verbatim; this is the same win available to any TS app whose hot kernel is recursive or loop-heavy with primitive arguments.",
                "同じソースから Bun / Node とコンパイル済バイナリを比較する wall-clock ベンチ — fib(40) 再帰数値計算。ramune compile --hybrid は 243 ms、JS-only compile は 358 ms、Bun は 364 ms、Node は 535 ms。バイナリ起動 ~16 ms を差し引いた compute-only: hybrid 227 ms、Bun 357 ms、Node 519 ms — Bun の Zig launcher による起動の優位は計算時間が支配する局面では消える。抽出される Go コードは picker が emit するものと同一であり、再帰 / ループ系で primitive 引数の hot kernel を持つ任意の TS アプリでこの効果が得られる。"
              )}
            </p>
          </div>

          <div style={{ marginTop: 36, paddingTop: 24, borderTop: "1px solid rgba(10,22,40,.06)" }}>
            <div style={{
              fontSize: 11, fontFamily: "JetBrains Mono, monospace",
              color: RAMUNE_BLUE, fontWeight: 600, letterSpacing: ".08em",
              textTransform: "uppercase", marginBottom: 14,
            }}>{tr("TinyGo standalone WASM · ramune compile --target wasm-wasi", "TinyGo 単一 WASM · ramune compile --target wasm-wasi")}</div>
            <p style={{ fontSize: 13, color: "rgba(10,22,40,.55)", maxWidth: 760, margin: "0 0 16px", lineHeight: 1.6 }}>
              {tr(
                "The same picker pipeline can target TinyGo instead of go, producing a self-contained WASI reactor (.wasm, ~110-320 KB) of the extracted Go alone — no JS runtime, no ramune host bundled. Numerics-only signatures get //go:wasmexport wrappers callable from any wasm host (wazero, wasmtime, browser-via-wasi-shim) after _initialize. Verified: add(2.5, 3.25)=5.75 and fib(10)=55 callable from a Go host through wazero's ExportedFunction lookup.",
                "同じ picker パイプラインで go の代わりに TinyGo をターゲットにすると、抽出された Go だけで完結する単一 WASI reactor (.wasm、~110-320 KB) が生成できる — JS ランタイムも ramune ホストもバンドルしない。数値型のみのシグネチャには //go:wasmexport ラッパーが付き、wazero / wasmtime / browser-via-wasi-shim など任意の WASM ホストから _initialize 後に呼び出せる。検証済み: wazero の ExportedFunction 経由で add(2.5, 3.25)=5.75 と fib(10)=55 が動作。"
              )}
            </p>
            <CodeBlock
              tabs={[
                { name: "CLI", code: `$ ${sy.k("ramune")} compile ${sy.s("--target wasm-wasi")} ${sy.s("-o")} app.wasm app.ts
${sy.c("# → 320 KB self-contained WASI reactor, no JS runtime")}
${sy.c("# → exports (call after _initialize):")}
${sy.c("#     fib(float64) float64")}` },
              ]}
            />
          </div>
        </div>
      </section>

      <DocsSection/>

      {/* Built-on strip */}
      <section style={{
        padding: "16px 56px 40px", maxWidth: 1280, margin: "0 auto", textAlign: "center",
      }}>
        <div style={{
          fontSize: 10.5, fontFamily: "JetBrains Mono, monospace",
          color: "rgba(10,22,40,.4)", letterSpacing: ".12em",
          textTransform: "uppercase", marginBottom: 14, fontWeight: 600,
        }}>
          {tr("Built on", "スタック")}
        </div>
        <div style={{
          fontSize: 13, color: "rgba(10,22,40,.6)", lineHeight: 1.9,
          fontFamily: "JetBrains Mono, monospace",
        }}>
          JavaScriptCore · Ekuma · purego · esbuild · typescript-go · rslint
        </div>
      </section>

      {/* Footer */}
      <footer style={{
        position: "relative", padding: "56px 56px 48px",
        borderTop: "1px solid rgba(10,22,40,.06)",
        background: "#fafcff", overflow: "hidden",
      }}>
        <div style={{
          position: "absolute", right: -20, top: -40, opacity: .12,
          transform: "rotate(8deg)", pointerEvents: "none",
        }}>
          <RamuneBottle width={140} height={360} withMarble={true} fizzy={false}/>
        </div>
        <div style={{ maxWidth: 1280, margin: "0 auto", display: "flex", alignItems: "flex-start", gap: 48, position: "relative" }}>
          <div style={{ maxWidth: 420 }}>
            <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 14 }}>
              <img src="assets/ramune.png" alt="" style={{ width: 28, height: 28, objectFit: "contain" }}/>
              <span style={{ fontSize: 16, fontWeight: 700, letterSpacing: "-.02em", fontFamily: "Inter Tight" }}>Ramune</span>
            </div>
            <div style={{ fontSize: 13, color: "rgba(10,22,40,.55)", lineHeight: 1.55 }}>
              {tr(
                "A JS/TS runtime with soundness-gated AOT native compilation. Embed it in Go, or download the CLI. Two backends behind one API (pure-Go Ekuma, JSC+JIT), self-hosted Workers-style modules.",
                "健全性ゲート付き AOT native コンパイルを備えた JS/TS ランタイム。Go に組み込むか、CLI をダウンロードして使う。2 バックエンド (純 Go の Ekuma / JSC+JIT) を 1 つの API で、セルフホスト Workers 対応。"
              )}
            </div>
          </div>
          <div style={{ flex: 1 }}/>
          <div style={{ display: "flex", flexDirection: "column", alignItems: "flex-end", gap: 18 }}>
            <div>
              <div style={{
                fontSize: 10.5, fontFamily: "JetBrains Mono, monospace",
                color: "rgba(10,22,40,.5)", letterSpacing: ".12em",
                textTransform: "uppercase", fontWeight: 600,
                textAlign: "right", marginBottom: 8,
              }}>
                {tr("Built on Ramune", "Ramune ベース")}
              </div>
              <div style={{
                fontSize: 12, color: "rgba(10,22,40,.65)", lineHeight: 1.9,
                fontFamily: "JetBrains Mono, monospace", textAlign: "right",
              }}>
                {[
                  { name: "Dark", url: "https://github.com/i2y/dark", tag: tr("Go SSR · Preact · htmx · WebView","Go SSR · Preact · htmx · WebView") },
                ].map((c) => (
                  <div key={c.name}>
                    <span style={{ color: "rgba(10,22,40,.35)" }}>{c.tag} · </span>
                    <a href={c.url} target="_blank" rel="noopener" style={{
                      color: "rgba(10,22,40,.8)", textDecoration: "none", fontWeight: 500,
                    }}>{c.name} ↗</a>
                  </div>
                ))}
              </div>
            </div>
            <div>
              <div style={{
                fontSize: 10.5, fontFamily: "JetBrains Mono, monospace",
                color: "rgba(10,22,40,.5)", letterSpacing: ".12em",
                textTransform: "uppercase", fontWeight: 600,
                textAlign: "right", marginBottom: 8,
              }}>
                {tr("Credits · thank you", "クレジット · ありがとうございます")}
              </div>
              <div style={{
                fontSize: 12, color: "rgba(10,22,40,.65)", lineHeight: 1.9,
                fontFamily: "JetBrains Mono, monospace", textAlign: "right",
              }}>
                {[
                  { name: "JavaScriptCore",  url: "https://webkit.org/",                          tag: tr("engine · JIT","エンジン · JIT") },
                  { name: "Ekuma",           url: "https://github.com/hajimehoshi/ekuma",         tag: tr("engine · pure Go","エンジン · pure Go") },
                  { name: "purego",          url: "https://github.com/ebitengine/purego",         tag: tr("Cgo-free FFI","Cgo-free FFI") },
                  { name: "esbuild",         url: "https://github.com/evanw/esbuild",             tag: tr("bundler","バンドラ") },
                  { name: "typescript-go",   url: "https://github.com/microsoft/typescript-go",   tag: tr("checker · fmt · emit","check · fmt · emit") },
                  { name: "rslint",          url: "https://github.com/web-infra-dev/rslint",      tag: tr("linter","lint") },
                  { name: "Bubbletea",       url: "https://github.com/charmbracelet/bubbletea",   tag: tr("TUI framework","TUI フレームワーク") },
                  { name: "Lipgloss",        url: "https://github.com/charmbracelet/lipgloss",    tag: tr("TUI styling","TUI スタイリング") },
                  { name: "glamour",         url: "https://github.com/charmbracelet/glamour",     tag: tr("Markdown render","Markdown レンダリング") },
                  { name: "wish",            url: "https://github.com/charmbracelet/wish",        tag: tr("SSH server","SSH サーバ") },
                ].map((c) => (
                  <div key={c.name}>
                    <span style={{ color: "rgba(10,22,40,.35)" }}>{c.tag} · </span>
                    <a href={c.url} target="_blank" rel="noopener" style={{
                      color: "rgba(10,22,40,.8)", textDecoration: "none", fontWeight: 500,
                    }}>{c.name} ↗</a>
                  </div>
                ))}
              </div>
            </div>
            {/* CC BY 4.0 asks for the credit where the work is used: the hero
                and the logo are both drawn from the Go Gopher. */}
            <div style={{
              fontFamily: "JetBrains Mono, monospace", fontSize: 11.5, color: "rgba(10,22,40,.5)",
              textAlign: "right", maxWidth: 460, lineHeight: 1.6,
            }}>
              {tr(
                <span>The gopher artwork includes the Go Gopher, originally designed by <a href="https://reneefrench.blogspot.com/" target="_blank" rel="noopener" style={{ color: "inherit" }}>Renée French</a>, licensed under <a href="https://creativecommons.org/licenses/by/4.0/" target="_blank" rel="noopener" style={{ color: "inherit" }}>Creative Commons Attribution 4.0</a>.</span>,
                <span>ゴーファーの絵には、もともと <a href="https://reneefrench.blogspot.com/" target="_blank" rel="noopener" style={{ color: "inherit" }}>Renée French</a> がデザインした Go Gopher を使っています。ライセンスは <a href="https://creativecommons.org/licenses/by/4.0/" target="_blank" rel="noopener" style={{ color: "inherit" }}>Creative Commons Attribution 4.0</a> です。</span>
              )}
            </div>
            <div style={{ fontFamily: "JetBrains Mono, monospace", fontSize: 11.5, color: "rgba(10,22,40,.5)" }}>
              MIT · © 2026 · <a href={GITHUB_URL} target="_blank" rel="noopener" style={{ color: "inherit", textDecoration: "none" }}>github.com/i2y/ramune</a>
            </div>
          </div>
        </div>
      </footer>
    </div>
  );
}

function DocsSection() {
  const { lang } = useLang();
  const groups = [
    { t: tr("Getting started", "はじめる"), d: tr("Install a prebuilt binary or go install, run your first file, pick an engine.", "ビルド済みのバイナリか go install で入れて、最初のファイルを動かし、エンジンを選ぶ。"), href: docsHref(lang, "install/") },
    { t: tr("Use the CLI", "CLI を使う"), d: tr("run · test · check · fmt · lint · compile · serve, packages and the sandbox.", "run · test · check · fmt · lint · compile · serve、パッケージ、サンドボックス。"), href: docsHref(lang, "cli/run/") },
    { t: tr("Native compilation", "ネイティブコンパイル"), d: tr("Hybrid AOT, native extension modules, standalone WASM, TypeScript to Go.", "ハイブリッド AOT、ネイティブ拡張モジュール、単体の WASM、TypeScript から Go へ。"), href: docsHref(lang, "aot/hybrid/") },
    { t: tr("Embed in Go", "Go に組み込む"), d: tr("Runtimes, Go ↔ JS calls, modules, HTTP and Workers, pools, sandboxes.", "ランタイム、Go と JS の呼び合い、モジュール、HTTP と Workers、プール、サンドボックス。"), href: docsHref(lang, "go/embed/") },
    { t: tr("Reference", "リファレンス"), d: tr("Node.js compatibility, Web APIs, every CLI command, performance.", "Node.js 互換性、Web API、全 CLI コマンド、性能。"), href: docsHref(lang, "reference/node/") },
  ];
  const facts = [
    { k: tr("Node.js", "Node.js"), v: tr("Node v26.14.0's own lib/*.js for buffer, fs, path, os, net, http, zlib, dns and util.inspect, over ports of Node's C++ bindings, checked against Node with differential test corpora.", "buffer、fs、path、os、net、http、zlib、dns、util.inspect は Node v26.14.0 の lib/*.js そのものを、Node の C++ バインディングの移植の上で動かし、Node との差分テストで確かめている。") },
    { k: "WPT", v: tr("More than 94% of over 62,000 Web Platform Tests subtests pass on both engines; more than half of the failures are Ed448 and X448, which Go does not implement.", "Web Platform Tests の 62,000 を超えるサブテストの 94% 以上が両エンジンで通る。落ちるものの半分以上は、Go が実装していない Ed448 と X448。") },
    { k: "WinterTC", v: tr("Implements the WinterTC Minimum Common Web API (ECMA-429), the API surface non-browser runtimes share, the same on both engines.", "WinterTC の Minimum Common Web API (ECMA-429) を実装。ブラウザ以外のランタイムが共通に持つ API で、両エンジンで同じように動く。") },
  ];
  return (
    <section id="docs" style={{ padding: "24px 56px 64px", maxWidth: 1280, margin: "0 auto", scrollMarginTop: 80 }}>
      <SectionEyebrow num="V">{tr("Documentation", "ドキュメント")}</SectionEyebrow>
      <h2 style={{
        fontFamily: "Inter Tight", fontSize: 40, letterSpacing: "-.025em",
        fontWeight: 600, margin: "10px 0 8px",
      }}>{tr("Everything else is in the docs.", "続きはドキュメントで。")}</h2>
      <p style={{ fontSize: 15, color: "rgba(10,22,40,.6)", maxWidth: 720, margin: "0 0 28px", lineHeight: 1.6 }}>
        {tr(
          "Task-by-task guides with examples for every feature, in English and Japanese.",
          "すべての機能を、例を添えて目的別に説明している。英語と日本語。"
        )}
      </p>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(5, 1fr)", gap: 14 }}>
        {groups.map((g) => (
          <a key={g.href} href={g.href} style={{
            padding: "18px 20px 22px", borderRadius: 14,
            border: "1px solid rgba(10,22,40,.08)", background: "#fff",
            display: "block", textDecoration: "none", color: "inherit",
          }}>
            <div style={{ fontSize: 15.5, fontWeight: 600, marginBottom: 8, letterSpacing: "-.01em" }}>
              {g.t} <span style={{ color: RAMUNE_BLUE }}>→</span>
            </div>
            <div style={{ fontSize: 13, lineHeight: 1.5, color: "rgba(10,22,40,.6)" }}>{g.d}</div>
          </a>
        ))}
      </div>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(3, 1fr)", gap: 28, marginTop: 36 }}>
        {facts.map((f) => (
          <div key={f.k} style={{ borderTop: `2px solid ${RAMUNE_AQUA}55`, paddingTop: 14 }}>
            <div style={{
              fontFamily: "JetBrains Mono, monospace", fontSize: 11, fontWeight: 600,
              color: RAMUNE_BLUE, letterSpacing: ".08em", textTransform: "uppercase", marginBottom: 8,
            }}>{f.k}</div>
            <div style={{ fontSize: 13.5, lineHeight: 1.55, color: "rgba(10,22,40,.7)" }}>{f.v}</div>
          </div>
        ))}
      </div>
      <div style={{ marginTop: 32 }}>
        <a href={docsHref(lang)} style={{
          padding: "12px 20px", borderRadius: 10,
          background: RAMUNE_INK, color: "#fff", fontSize: 14, fontWeight: 600,
          display: "inline-flex", alignItems: "center", gap: 10,
          boxShadow: "0 8px 24px -10px rgba(10,22,40,.6)", textDecoration: "none",
        }}>
          <Marble size={18}/>
          {tr("Open the documentation", "ドキュメントを開く")}
        </a>
      </div>
    </section>
  );
}

function SectionEyebrow({ num, children }) {
  return (
    <div style={{
      display: "flex", alignItems: "center", gap: 10,
      fontFamily: "JetBrains Mono, monospace", fontSize: 11,
      color: RAMUNE_BLUE, fontWeight: 600, letterSpacing: ".08em",
      textTransform: "uppercase",
    }}>
      <span style={{ color: "rgba(10,22,40,.3)" }}>§ {num}</span>
      <span style={{ flex: "0 0 24px", height: 1, background: RAMUNE_BLUE, opacity: .4 }}/>
      <span>{children}</span>
    </div>
  );
}

function BackendTable() {
  const rows = [
    { k: tr("Engine","エンジン"), ek: tr("Ekuma (pure Go)","Ekuma (純 Go)"), jsc: "JavaScriptCore (purego)" },
    { k: "JIT", jsc: "✓", ek: "—" },
    { k: tr("Platforms","対応OS"), jsc: "macOS · Linux", ek: "macOS · Linux · Windows" },
    { k: tr("System deps","システム依存"), jsc: tr("mac: none · linux: libjsc","mac: 無 · linux: libjsc"), ek: tr("none","無") },
    { k: tr("Spec coverage","仕様準拠"), jsc: "ES2023", ek: tr("nearly all ES2026 · Intl","ES2026 のほぼ全部 · Intl あり") },
    { k: tr("Best for","最適用途"), jsc: tr("throughput · HTTP","スループット · HTTP"), ek: tr("portability · scratch img · time limits","ポータビリティ · scratch image · 実行時間制限") },
  ];
  const colHead = (name, tag, hi) => (
    <th style={{
      padding: "14px 16px", textAlign: "left",
      borderBottom: `1px solid ${hi ? RAMUNE_BLUE : "rgba(10,22,40,.08)"}`,
      background: hi ? "#f0f6ff" : "transparent",
      borderRadius: hi ? "8px 8px 0 0" : 0,
    }}>
      <div style={{ fontSize: 14, fontWeight: 600, color: RAMUNE_INK }}>{name}</div>
      <div style={{ fontSize: 11, fontFamily: "JetBrains Mono, monospace", color: hi ? RAMUNE_BLUE : "rgba(10,22,40,.5)", marginTop: 3 }}>{tag}</div>
    </th>
  );
  return (
    <div style={{ border: "1px solid rgba(10,22,40,.08)", borderRadius: 12, overflow: "hidden", background: "#fff" }}>
      <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 13.5 }}>
        <thead>
          <tr>
            <th style={{ padding: "14px 16px", textAlign: "left", borderBottom: "1px solid rgba(10,22,40,.08)", fontSize: 12, fontWeight: 500, color: "rgba(10,22,40,.5)" }}>
              {tr("Backend","バックエンド")}
            </th>
            {colHead("Ekuma", "default", true)}
            {colHead("JSC", "-tags jsc")}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={r.k} style={{ borderBottom: i === rows.length - 1 ? "none" : "1px solid rgba(10,22,40,.05)" }}>
              <td style={{ padding: "12px 16px", fontWeight: 500, color: "rgba(10,22,40,.75)" }}>{r.k}</td>
              <td style={{ padding: "12px 16px", background: "#f8fbff", color: RAMUNE_INK, fontWeight: 500 }}>{r.ek}</td>
              <td style={{ padding: "12px 16px", color: "rgba(10,22,40,.8)" }}>{r.jsc}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function QuickstartSection() {
  const cliCode = `${sy.c("# easiest: a prebuilt binary, no Go toolchain needed")}
${sy.c("#   github.com/i2y/ramune/releases: macOS · Linux · Windows")}
$ ${sy.f("tar")} -xzf ramune-0.27.0-darwin-arm64.tar.gz
$ ${sy.f("sudo mv")} ramune ramune-toolchain /usr/local/bin/

${sy.c("# or via Go: pure Go on any OS, Windows included")}
${sy.c("# (no JIT; add -tags nowebview for a static Linux binary)")}
$ ${sy.f("go install")} github.com/i2y/ramune/cmd/ramune@latest
$ ${sy.f("go install")} github.com/i2y/ramune/cmd/ramune-toolchain@latest

${sy.c("# JavaScriptCore + JIT on macOS/Linux: build with -tags jsc")}
$ ${sy.f("go install")} ${sy.k("-tags")} jsc github.com/i2y/ramune/cmd/ramune@latest
$ ${sy.f("ramune")} setup-jit   ${sy.c("# macOS: enable JIT (~10× faster)")}

${sy.c("# run a .ts file")}
$ ${sy.f("ramune")} run hello.ts

${sy.c("# untrusted code: language-level deny-all + allowlists")}
$ ${sy.f("ramune")} run ${sy.k("--sandbox")} \\
    ${sy.k("--allow-net")} example.com:443 \\
    ${sy.k("--allow-read")} ./data \\
    untrusted.ts

${sy.c("# ramune serve: commit the policy next to your handler")}
$ ${sy.f("cat")} ramune.toml
[${sy.t("permissions")}]
net        = ${sy.s('"granted"')}
net_hosts  = [${sy.s('"example.com:443"')}]
read       = ${sy.s('"granted"')}
read_paths = [${sy.s('"./data"')}]

${sy.c("# optional extra layer: Docker")}
$ ${sy.f("ramune")} run ${sy.k("--docker")} ${sy.k("--docker-memory")} 256 untrusted.ts`;

  const goCode = `${sy.c("// same knobs, from the Go embedding API")}
rt, _ := ramune.${sy.f("New")}(
  ramune.${sy.f("WithPermissions")}(&ramune.Permissions{
    Read:      ramune.PermGranted,
    ReadPaths: []${sy.t("string")}{${sy.s('"./data"')}},
    Net:       ramune.PermGranted,
    NetHosts:  []${sy.t("string")}{${sy.s('"example.com:443"')}},
    Write:     ramune.PermDenied,
    Env:       ramune.PermDenied,
    Run:       ramune.PermDenied,
  }),
  ramune.${sy.f("WithResourceLimits")}(ramune.ResourceLimits{
    MaxExecutionTime: 5 * time.Second,  ${sy.c("// stop runaway scripts")}
  }),
)
${sy.k("defer")} rt.${sy.f("Close")}()
rt.${sy.f("Eval")}(userScript)

${sy.c("// Ekuma, the default backend, enforces the time limit")}
${sy.c("// above; JSC (-tags jsc) ignores ResourceLimits")}

${sy.c("// optional extra layer: Docker containment")}
ramune.${sy.f("SandboxRun")}(${sy.s('"untrusted.ts"')}, &ramune.SandboxConfig{
  Image: ${sy.s('"ubuntu:24.04"')}, MemoryMB: 256, NoNetwork: ${sy.k("true")},
})`;

  return (
    <section id="quickstart" style={{ padding: "40px 56px 40px", maxWidth: 1280, margin: "0 auto", scrollMarginTop: 80 }}>
      <SectionEyebrow num="I">{tr("Quickstart", "クイックスタート")}</SectionEyebrow>
      <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 48, alignItems: "start" }}>
        <div>
          <h2 style={{
            fontFamily: "Inter Tight", fontSize: 40, letterSpacing: "-.025em",
            fontWeight: 600, margin: "10px 0 12px",
          }}>{tr(
            <>Try it from the CLI<br/>in one line.</>,
            <>CLI でまず動かす、<br/>1 行から。</>
          )}</h2>
          <p style={{ fontSize: 15.5, color: "rgba(10,22,40,.65)", lineHeight: 1.6, marginBottom: 22, maxWidth: 520 }}>
            {tr(
              "One download (or one go install) and you have run · test · repl · check · fmt · lint · compile · serve. Sandboxing is layered — language-level deny-all / allow-lists on every backend, plus execution-time caps from Go on Ekuma, the default backend. Permissions use the same knobs from CLI flags, ramune.toml, or Go options.",
              "ダウンロード 1 回 (または go install 1 回) で run · test · repl · check · fmt · lint · compile · serve が揃う。サンドボックスは多層構造 — どのバックエンドでも言語層の deny-all / allow-list が効き、既定の Ekuma バックエンドなら Go から実行時間の上限もかけられる。権限は CLI フラグ・ramune.toml・Go Option いずれも同じ設定項目。"
            )}
          </p>
          <div style={{ display: "flex", flexDirection: "column", gap: 10, maxWidth: 520 }}>
            {[
              { k: "Ekuma (default)", v: tr("Engine: a pure-Go engine with no file, network or process APIs of its own, so scripts reach the host only through permission-gated bridges. From Go, ResourceLimits.MaxExecutionTime stops runaway scripts. Complements (doesn't replace) --sandbox.","エンジン: 自前のファイル・ネットワーク・プロセス API を持たない純 Go エンジンで、スクリプトがホストに触れるのは権限チェック付きのブリッジ経由だけ。Go からは ResourceLimits.MaxExecutionTime で暴走スクリプトを止められる。--sandbox とは補完関係 (置き換えではない)。") },
              { k: "--sandbox", v: tr("Runtime: deny read / write / net / env / subprocess by default.","実行時: read / write / net / env / subprocess を既定で deny。") },
              { k: "--allow-{read,write,net,env,run}", v: tr("Comma-separated allowlists; empty value grants all.","カンマ区切りの allowlist (空指定で全許可)。") },
              { k: "ramune.toml", v: tr("[permissions] — commit the policy next to your handler.","[permissions] セクションにハンドラと並べてコミット。") },
              { k: tr("Go options","Go Option"), v: tr("WithPermissions · WithResourceLimits · NewSandboxRuntime — identical knobs from Go.","WithPermissions / WithResourceLimits / NewSandboxRuntime で Go からも同じ項目を設定。") },
              { k: "--docker · --docker-memory", v: tr("Optional extra layer: wrap the script in a Docker container.","任意の追加層: スクリプトを Docker コンテナで包む。") },
            ].map((r) => (
              <div key={r.k} style={{
                display: "grid", gridTemplateColumns: "210px 1fr", gap: 14,
                padding: "10px 0", borderBottom: "1px dashed rgba(10,22,40,.08)",
                fontSize: 13.5,
              }}>
                <div style={{ color: "rgba(10,22,40,.5)", fontFamily: "JetBrains Mono, monospace", fontSize: 11.5 }}>{r.k}</div>
                <div style={{ color: RAMUNE_INK }}>{r.v}</div>
              </div>
            ))}
          </div>
        </div>
        <CodeBlock
          tabs={[
            { name: "CLI", code: cliCode },
            { name: "Go", code: goCode },
          ]}
        />
      </div>
    </section>
  );
}

function HybridSection() {
  const hybridCode = `${sy.c("// app.ts — no annotations, no new syntax")}
${sy.k("export")} ${sy.k("function")} ${sy.f("fib")}(n: ${sy.t("number")}): ${sy.t("number")} {
  ${sy.k("return")} n &lt; 2 ? n : ${sy.f("fib")}(n - 1) + ${sy.f("fib")}(n - 2);
}

${sy.c("// $ ramune compile --hybrid-report -o myapp app.ts")}
${sy.c("//   extracted  function fib")}
${sy.c("//   skipped    function bucketSign  [unhandled-ast-kind]")}
${sy.c("//   1 extracted, 1 skipped")}`;

  const goCode = `${sy.c("// generated Go, linked into the same binary")}
${sy.k("package")} hybrid

${sy.k("func")} ${sy.f("Fib")}(n ${sy.t("float64")}) ${sy.t("float64")} {
  ${sy.k("if")} n &lt; 2 {
    ${sy.k("return")} n
  }
  ${sy.k("return")} ${sy.f("Fib")}(n-1) + ${sy.f("Fib")}(n-2)
}

${sy.c("// fib(30) on Ekuma:   34.2 ms → 2.2 ms (15.6×)")}
${sy.c("// fib(30) on JSC+JIT: 3.0 ms → 2.0 ms  (1.47×)")}`;

  return (
    <section id="hybrid" style={{ padding: "40px 56px 60px", maxWidth: 1280, margin: "0 auto", scrollMarginTop: 80 }}>
      <SectionEyebrow num="III">{tr("Hybrid compilation", "ハイブリッドコンパイル")}</SectionEyebrow>
      <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 48, alignItems: "start" }}>
        <div>
          <h2 style={{
            fontFamily: "Inter Tight", fontSize: 40, letterSpacing: "-.025em",
            fontWeight: 600, margin: "10px 0 12px",
          }}>
            {tr(
              <>Extract typed<br/>functions to Go.</>,
              <>型付き関数を<br/>Go に抽出。</>
            )}
          </h2>
          <p style={{ fontSize: 15.5, color: "rgba(10,22,40,.65)", lineHeight: 1.6, marginBottom: 22, maxWidth: 520 }}>
            {tr(
              "ramune compile --hybrid statically picks every function whose signature and body are provably semantically equivalent in Go, emits the Go source, and links it into the same binary. Rejected functions keep running on the JS floor — adding --hybrid never breaks correctness. Biggest wins on Ekuma, the no-JIT pure-Go backend.",
              "ramune compile --hybrid は、シグネチャと本体が Go と静的に等価と証明できる関数だけを抽出し、Go ソースを生成して同一バイナリにリンクします。抽出されなかった関数は JS フロアでそのまま動作 — --hybrid 追加で挙動が壊れることはありません。JIT のない純 Go バックエンド Ekuma で最大の効果。"
            )}
          </p>
          <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
            {[
              { k: tr("Picker","ピッカー"), v: tr("Soundness-gated: signature + body AST must be statically equivalent to Go. No runtime profiling.","健全性ゲート: シグネチャと本体 AST が Go と静的に等価と証明できる関数のみ。実行時プロファイリングは使わない。") },
              { k: tr("Codegen","コード生成"), v: tr(".go files emitted alongside app.ts; go build links them into the compiled binary",".go ファイルを app.ts と並べて生成、go build でコンパイル済みバイナリにリンク") },
              { k: tr("Rejected","不採用関数"), v: tr("Keep running on the JS floor at the same speed as a JS-only build","JS フロアでそのまま実行、JS-only ビルドと同速度") },
              { k: tr("Biggest wins","最大の効果"), v: tr("Ekuma (no JIT): 8×–17× on the recursive fib kernel in the examples","Ekuma (JIT 無し): examples の再帰 fib カーネルで 8×–17×") },
            ].map((r) => (
              <div key={r.k} style={{
                display: "grid", gridTemplateColumns: "130px 1fr", gap: 14,
                padding: "10px 0", borderBottom: "1px dashed rgba(10,22,40,.08)",
                fontSize: 13.5,
              }}>
                <div style={{ color: "rgba(10,22,40,.5)", fontFamily: "JetBrains Mono, monospace", fontSize: 12 }}>{r.k}</div>
                <div style={{ color: RAMUNE_INK }}>{r.v}</div>
              </div>
            ))}
          </div>
          <div style={{
            marginTop: 22, display: "inline-flex", alignItems: "center", gap: 8,
            padding: "6px 12px", borderRadius: 999,
            background: `${RAMUNE_BLUE}12`, color: RAMUNE_BLUE,
            fontSize: 12, fontWeight: 600, fontFamily: "JetBrains Mono, monospace",
          }}>
            <Marble size={12}/>
            fib(30) on Ekuma: 34.2 ms → 2.2 ms · 15.6×
          </div>
        </div>
        <CodeBlock
          tabs={[
            { name: "app.ts", code: hybridCode },
            { name: "generated.go", code: goCode },
          ]}
        />
      </div>
    </section>
  );
}

function BenchChart({ title, bars, max }) {
  return (
    <div>
      <div style={{
        fontSize: 12, fontFamily: "JetBrains Mono, monospace",
        color: "rgba(10,22,40,.55)", marginBottom: 16,
      }}>{title}</div>
      <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        {bars.map((b) => (
          <div key={b.l} style={{ display: "grid", gridTemplateColumns: "160px 1fr 110px", alignItems: "center", gap: 12 }}>
            <div style={{ fontSize: 12.5, color: b.hi ? RAMUNE_INK : "rgba(10,22,40,.7)", fontWeight: b.hi ? 600 : 500, display: "flex", alignItems: "center", gap: 6 }}>
              {b.l}
              {b.badge && <span style={{
                fontSize: 9, padding: "1px 5px", borderRadius: 3,
                background: RAMUNE_BLUE, color: "#fff", fontWeight: 700, letterSpacing: ".04em",
              }}>{b.badge}</span>}
            </div>
            <div style={{ height: 22, background: "rgba(10,22,40,.04)", borderRadius: 4, position: "relative" }}>
              <div style={{
                position: "absolute", left: 0, top: 0, bottom: 0,
                width: `${Math.max(1, (b.v / max) * 100)}%`,
                background: b.hi ? `linear-gradient(90deg, ${RAMUNE_BLUE}, ${RAMUNE_AQUA})` : "rgba(10,22,40,.2)",
                borderRadius: 4,
                transition: "width .6s",
              }}/>
            </div>
            <div style={{ fontSize: 12, fontFamily: "JetBrains Mono, monospace", color: b.hi ? RAMUNE_BLUE : "rgba(10,22,40,.6)", textAlign: "right", fontWeight: b.hi ? 600 : 400 }}>{b.label}</div>
          </div>
        ))}
      </div>
    </div>
  );
}

export { VariantB };
