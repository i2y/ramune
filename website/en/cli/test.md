# Test

`ramune test` finds your test files and runs them with a built-in, Jest-style API: `describe`, `test`, `expect`, `jest.fn()` and `jest.spyOn()`. There is nothing to install and nothing to configure, and TypeScript tests run as they are.

## Write a test

```ts title="cart.ts"
export class Cart {
  items: { name: string; price: number }[] = [];
  add(name: string, price: number) {
    this.items.push({ name, price });
  }
  total(): number {
    return this.items.reduce((sum, item) => sum + item.price, 0);
  }
}
```

```ts title="cart.test.ts"
import { Cart } from "./cart";

describe("Cart", () => {
  let cart: Cart;

  beforeEach(() => {
    cart = new Cart();
  });

  test("starts empty", () => {
    expect(cart.items).toHaveLength(0);
    expect(cart.total()).toBe(0);
  });

  test("adds up prices", () => {
    cart.add("tea", 3.5);
    cart.add("cake", 4);
    expect(cart.total()).toBeCloseTo(7.5);
    expect(cart.items.map((i) => i.name)).toEqual(["tea", "cake"]);
  });

  test.todo("applies discounts");
});

test("mocks a callback", () => {
  const notify = jest.fn().mockReturnValue(true);
  expect(notify("paid")).toBe(true);
  expect(notify).toHaveBeenCalledWith("paid");
  expect(notify).toHaveBeenCalledTimes(1);
});
```

```console
$ ramune test
 cart.test.ts
  ✓ Cart > starts empty (1ms)
  ✓ Cart > adds up prices (0ms)
  ◌ Cart > applies discounts (todo)
  ✓ mocks a callback (0ms)

 3 passed, 1 skipped (55ms)
```

`describe`, `test`, `expect` and the rest are globals in test files: no imports needed.

## Run tests

```bash
ramune test                  # every test file under the current directory
ramune test src/             # every test file under src/
ramune test cart.test.ts     # one file
```

- Test files are named `*.test.ts`, `*.test.js`, `*.spec.ts`, `*.spec.js`, `*_test.ts` or `*_test.js`. Ramune skips `node_modules`.
- The argument is a file or a directory. It is not a name pattern: `ramune test cart` finds nothing unless `cart` is a directory.
- Each file runs in a fresh runtime with the Node.js APIs and `fetch`, so files cannot leak state into each other.
- `-p <package>` loads an npm package for the run, as in [`ramune run -p`](run.md#add-npm-packages-with--p).

`ramune test` exits with status 1 when a test fails, when a file fails to load, or when it finds no test files; otherwise with 0. That is all a CI job needs.

## Read a failure

```ts title="math.test.ts"
test("adds numbers", () => {
  expect(0.1 + 0.2).toBe(0.3);
});
```

```console
$ ramune test math.test.ts
 math.test.ts
  ✗ adds numbers (0ms)
    Error: Expected 0.3 but got 0.30000000000000004

 0 passed, 1 failed (50ms)
```

Use `toBeCloseTo` for numbers like these.

## Use the test API

| Function | What it does |
|---|---|
| `describe(name, fn)` | Groups tests. Names nest: `Cart > adds up prices`. |
| `test(name, fn)`, `it(name, fn)` | Defines and runs a test. |
| `test.skip(name, fn)` | Reports the test as skipped without running it. |
| `test.todo(name)` | Reports a test you have yet to write. |
| `beforeEach(fn)`, `afterEach(fn)` | Run around each test of the current `describe` and the ones inside it. |

### Matchers

`expect(value)` has these matchers:

- Equality: `toBe` (`===`), `toEqual` (compares the values' JSON).
- Truth: `toBeTruthy`, `toBeFalsy`, `toBeNull`, `toBeUndefined`, `toBeDefined`.
- Numbers: `toBeGreaterThan`, `toBeGreaterThanOrEqual`, `toBeLessThan`, `toBeLessThanOrEqual`, `toBeCloseTo(n, digits = 2)`.
- Strings and arrays: `toContain`, `toHaveLength`, `toMatch` (a substring or a regular expression).
- Objects and errors: `toBeInstanceOf`, `toThrow` (optionally with a substring of the message).
- Mocks: `toHaveBeenCalled`, `toHaveBeenCalledTimes`, `toHaveBeenCalledWith`, `toHaveReturnedWith`.
- Negation: `expect(value).not.` with `toBe`, `toEqual`, `toContain`, `toBeNull`, `toBeUndefined` or `toThrow`.

### Mocks and spies

```ts title="mock.test.ts"
test("mocks and spies", () => {
  const fetchUser = jest.fn()
    .mockReturnValueOnce({ name: "Ada" })
    .mockReturnValue(null);
  expect(fetchUser()).toEqual({ name: "Ada" });
  expect(fetchUser()).toBeNull();

  const spy = jest.spyOn(console, "log");
  console.log("done");
  expect(spy).toHaveBeenCalledWith("done");
  spy.mockRestore();
});
```

A mock function records its calls in `mock.calls`, `mock.results` and `mock.instances`, and has `mockImplementation`, `mockReturnValue`, `mockResolvedValue` and `mockRejectedValue` (each also with `Once`), `mockClear` and `mockReset`. `jest.spyOn(object, method)` replaces a method with a mock that calls the original; `mockRestore()` puts the original back. `jest.clearAllMocks()` and `jest.resetAllMocks()` act on every mock.

### Import from bun:test

Tests written for Bun run unchanged:

```ts
import { describe, test, expect, mock, spyOn } from "bun:test";

describe("bun:test", () => {
  test("works", () => {
    const fn = mock(() => 42);
    expect(fn()).toBe(42);
  });
});
```

`bun:test` also exports `it`, `beforeEach`, `afterEach`, `beforeAll`, `afterAll` and `jest`.

## Know the limits

The runner covers synchronous unit tests well. Some parts of the Jest API are missing or do not work yet:

!!! warning "Not supported yet"
    - **Async tests:** a test that returns a Promise passes when the function returns. An assertion that fails after an `await`, or a rejected Promise, is not reported.
    - **`beforeAll` and `afterAll`** are accepted but never run.
    - **`test.only`** does not limit the run: every test runs.
    - `jest.mock()` does nothing, and there is no `describe.skip`, `describe.only`, `test.each`, `expect(...).resolves` or `.rejects`, `toStrictEqual`, `toMatchObject`, or snapshot testing.
    - `toEqual` compares JSON, so the order of object keys matters, and `Map`, `Set` and `undefined` properties are not compared.

## Next steps

- [Run scripts](run.md): run the code you test.
- [Type-check, format and lint](check-fmt-lint.md): the other checks for CI.
- [Packages and bundles](packages.md): add test helpers from npm.
