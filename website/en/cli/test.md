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

- A test file's name ends in `.test`, `_test`, `.spec` or `_spec`, then `.js`, `.ts` or `.tsx`: `cart.test.ts`, `api_spec.js`. Ramune skips `node_modules`.
- The argument is a file or a directory. It is not a name pattern: `ramune test cart` finds nothing unless `cart` is a directory.
- Each file runs in a fresh runtime with the Node.js APIs and `fetch`, so files cannot leak state into each other.
- `--timeout <ms>` sets how long each test and hook may run: 5000 by default (see [Async tests and timeouts](#async-tests-and-timeouts)).
- `-p <package>` loads an npm package for the run, as in [`ramune run -p`](run.md#add-npm-packages-with--p).

`ramune test` exits with status 1 when a test fails, when a file fails to load, or when it finds no test files; otherwise with 0. That is all a CI job needs.

The report goes to standard error. Its marks and totals are colored as Node.js decides colors: when standard error is a terminal with more than two colors, or when `FORCE_COLOR` asks for colors. Without `FORCE_COLOR`, a non-empty `NO_COLOR` turns them off (see [Environment variables](../reference/cli.md#environment-variables-and-env-files)).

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
| `test(name, fn, timeout?)`, `it(name, fn, timeout?)` | Defines a test. |
| `beforeAll(fn)`, `afterAll(fn)` | Run once before and once after the tests of the current `describe`, or of the file at the top level. |
| `beforeEach(fn)`, `afterEach(fn)` | Run around each test of the current `describe` and the ones inside it. |
| `test.skip`, `describe.skip` | Report the tests as skipped without running them. |
| `test.only`, `describe.only` | Run only these tests of the file. Its other tests are reported as skipped. |
| `test.todo(name)`, `describe.todo` | Report tests you have yet to write. |
| `test.each(table)`, `describe.each(table)` | Define one test or group per row of a table. |
| `test.if(condition)`, `test.skipIf(condition)`, `test.todoIf(condition)`, `describe.if`, `describe.skipIf` | Run, skip or mark as todo depending on a condition. |

### Async tests and timeouts

A test or a hook can be `async`, return a Promise, or take a `done` callback. The runner waits for it: a rejected Promise, or an assertion that fails after an `await`, fails the test.

```ts title="users.test.ts"
const db = { users: [] as string[], open: false };

beforeAll(async () => {
  await new Promise((r) => setTimeout(r, 10));
  db.open = true;
});

afterAll(() => {
  db.open = false;
});

describe("users", () => {
  test("the database is open", () => {
    expect(db.open).toBe(true);
  });

  test("loads a user", async () => {
    const user = await Promise.resolve({ name: "Ada", roles: ["admin"] });
    expect(user).toEqual({ name: "Ada", roles: ["admin"] });
    await expect(Promise.resolve(42)).resolves.toBe(42);
    await expect(Promise.reject(new Error("gone"))).rejects.toThrow("gone");
  });

  test.each([
    [1, 1, 2],
    [2, 3, 5],
  ])("add(%i, %i) is %i", (a, b, sum) => {
    expect(a + b).toBe(sum);
  });

  test("waits too long", async () => {
    await new Promise((r) => setTimeout(r, 200));
  }, 50);
});
```

```console
$ ramune test users.test.ts
 users.test.ts
  ✓ users > the database is open (0ms)
  ✓ users > loads a user (0ms)
  ✓ users > add(1, 1) is 2 (0ms)
  ✓ users > add(2, 3) is 5 (0ms)
  ✗ users > waits too long (51ms)
    Error: test timed out after 50ms

 4 passed, 1 failed (115ms)
```

- `expect(promise).resolves` and `.rejects` wait for the Promise, then apply the matcher to its value or its error. `await` them, or return them from the test.
- Each test and hook may run for 5 seconds. A number after the function (`50` above), or `{ timeout: 50 }`, sets the limit of that test or hook. `--timeout <ms>` changes the default for the run, and `jest.setTimeout(ms)` (`setDefaultTimeout` in `bun:test`) for the file. `0` means no limit.
- `test.each` takes an array of rows. A row that is an array gives the test its elements as arguments; any other row is the one argument. The name takes printf-style placeholders (`%s`, `%d`, `%i`, `%p`, `%j`, and `%#` for the row's index), or `$name` for a property of an object row.

### Matchers

`expect(value)` has these matchers:

- Equality: `toBe` (`Object.is`), `toEqual` (compares contents recursively, `Map`, `Set`, dates and typed arrays included, and ignores properties whose value is `undefined`), `toStrictEqual` (also compares those properties, array holes and classes), `toMatchObject` (only the properties of the expected object).
- Truth: `toBeTruthy`, `toBeFalsy`, `toBeNull`, `toBeUndefined`, `toBeDefined`, `toBeNaN`.
- Numbers: `toBeGreaterThan`, `toBeGreaterThanOrEqual`, `toBeLessThan`, `toBeLessThanOrEqual`, `toBeCloseTo(n, digits = 2)`.
- Strings and arrays: `toContain`, `toContainEqual`, `toHaveLength`, `toMatch` (a substring or a regular expression).
- Objects and errors: `toHaveProperty(path, value?)`, `toBeInstanceOf`, `toBeTypeOf`, `toThrow` (optionally with a substring or a regular expression for the message, an error class, or an error).
- Mocks: `toHaveBeenCalled`, `toHaveBeenCalledTimes`, `toHaveBeenCalledWith`, `toHaveBeenLastCalledWith`, `toHaveBeenNthCalledWith`, `toHaveReturned`, `toHaveReturnedTimes`, `toHaveReturnedWith`, and Jest's older names for them (`toBeCalled`, `toBeCalledWith`, ...).

Every matcher also works after `.not`, `.resolves` and `.rejects`. In an expected value of `toEqual`, `toMatchObject`, `toHaveBeenCalledWith` and the like, `expect.anything()`, `expect.any(Number)`, `expect.objectContaining({...})`, `expect.arrayContaining([...])`, `expect.stringContaining("...")` and `expect.stringMatching(/.../)` match a kind of value. `expect.assertions(n)` fails a test that does not make exactly `n` assertions, and `expect.hasAssertions()` one that makes none.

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

A mock function records its calls in `mock.calls`, `mock.results` and `mock.instances`, and has `mockImplementation`, `mockReturnValue`, `mockResolvedValue` and `mockRejectedValue` (each also with `Once`), `mockReturnThis`, `mockClear` and `mockReset`. `jest.spyOn(object, method)` replaces a method with a mock that calls the original; `mockRestore()` puts the original back. `jest.clearAllMocks()`, `jest.resetAllMocks()` and `jest.restoreAllMocks()` act on every mock, and `jest.isMockFunction(f)` tells whether `f` is one.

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

`bun:test` also exports `it`, `beforeEach`, `afterEach`, `beforeAll`, `afterAll`, `setDefaultTimeout` and `jest`.

## Know the limits

!!! warning "Not supported yet"
    - Module mocks: `jest.mock()` and `jest.unmock()` do nothing.
    - Snapshot testing (`toMatchSnapshot`), fake timers (`jest.useFakeTimers`) and `expect.extend`.
    - Tables written as tagged templates in `test.each`. Use an array of rows.
    - Concurrent tests: the tests of a file run one at a time, in order.
    - Choosing tests by name (`-t`), watch mode and coverage.

## Next steps

- [Run scripts](run.md): run the code you test.
- [Type-check, format and lint](check-fmt-lint.md): the other checks for CI.
- [Packages and bundles](packages.md): add test helpers from npm.
