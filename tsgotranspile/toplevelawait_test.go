package tsgotranspile

import "testing"

func TestHasTopLevelAwait(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
		source   string
		want     bool
	}{
		{
			name:     "top-level await expression",
			fileName: "entry.js",
			source:   `const v = await Promise.resolve(1);`,
			want:     true,
		},
		{
			name:     "top-level await parenthesized without a space",
			fileName: "entry.js",
			source:   `const v = await(Promise.resolve(1));`,
			want:     true,
		},
		{
			name:     "await in top-level if",
			fileName: "entry.js",
			source:   `if (flag) { await work(); }`,
			want:     true,
		},
		{
			name:     "await in top-level for",
			fileName: "entry.js",
			source:   `for (let i = 0; i < 2; i++) { await work(); }`,
			want:     true,
		},
		{
			name:     "await in top-level try",
			fileName: "entry.js",
			source:   `try { await work(); } catch (e) {}`,
			want:     true,
		},
		{
			name:     "await in top-level block",
			fileName: "entry.js",
			source:   `{ await work(); }`,
			want:     true,
		},
		{
			name:     "await in computed property name",
			fileName: "entry.js",
			source:   `const o = { [await key]: 1 };`,
			want:     true,
		},
		{
			name:     "await in call argument",
			fileName: "entry.js",
			source:   `console.log(await work());`,
			want:     true,
		},
		{
			name:     "for await",
			fileName: "entry.js",
			source:   `for await (const x of xs) { consume(x); }`,
			want:     true,
		},
		{
			name:     "await using",
			fileName: "entry.js",
			source:   `await using resource = open();`,
			want:     true,
		},
		{
			name:     "TypeScript syntax",
			fileName: "entry.ts",
			source:   `const v: number = await Promise.resolve(1);`,
			want:     true,
		},
		{
			name:     "no import or export still parsed as module",
			fileName: "entry.cjs",
			source:   `const v = await Promise.resolve(1);`,
			want:     true,
		},
		{
			name:     "class field computed property name",
			fileName: "entry.js",
			source:   `class C { [await key] = 1; }`,
			want:     true,
		},
		{
			name:     "class method computed property name",
			fileName: "entry.js",
			source:   `class C { [await key]() {} }`,
			want:     true,
		},
		{
			name:     "class heritage expression",
			fileName: "entry.js",
			source:   `class C extends (await base) {}`,
			want:     true,
		},
		{
			name:     "await only in async function",
			fileName: "entry.js",
			source:   `async function f() { await work(); }`,
			want:     false,
		},
		{
			name:     "await only in async arrow function",
			fileName: "entry.js",
			source:   `const f = async () => { await work(); };`,
			want:     false,
		},
		{
			name:     "await only in async object method",
			fileName: "entry.js",
			source:   `const o = { async m() { await work(); } };`,
			want:     false,
		},
		{
			name:     "await only in async class method",
			fileName: "entry.js",
			source:   `class C { async m() { await work(); } }`,
			want:     false,
		},
		{
			name:     "await only in class static block",
			fileName: "entry.js",
			source:   `class C { static { await work(); } }`,
			want:     false,
		},
		{
			name:     "await only in class field initializer",
			fileName: "entry.js",
			source:   `class C { x = await work(); }`,
			want:     false,
		},
		{
			name:     "await only in string",
			fileName: "entry.js",
			source:   `const s = "await work()";`,
			want:     false,
		},
		{
			name:     "await only in template text",
			fileName: "entry.js",
			source:   "const s = `await work()`;",
			want:     false,
		},
		{
			name:     "await only in comments",
			fileName: "entry.js",
			source:   "// await work()\n/* await work() */\nconst x = 1;",
			want:     false,
		},
		{
			name:     "await only in regex",
			fileName: "entry.js",
			source:   `const r = /await work()/;`,
			want:     false,
		},
		{
			name:     "empty file",
			fileName: "entry.js",
			source:   ``,
			want:     false,
		},
		{
			name:     "syntax error",
			fileName: "entry.js",
			source:   `const x = ;`,
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasTopLevelAwait(tt.source, tt.fileName); got != tt.want {
				t.Fatalf("HasTopLevelAwait() = %v, want %v", got, tt.want)
			}
		})
	}
}
