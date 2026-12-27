import { describe, test, expect, beforeEach, afterEach, spyOn } from "bun:test";
import { runInit } from "../src/commands/init";
import {
  loadConfig,
  readConfig,
  writeConfig,
  resolveEnvironment,
  suggestEnvironment,
} from "../src/lib/config";
import { join } from "path";
import { tmpdir } from "os";
import {
  chmod,
  lstat,
  mkdir,
  mkdtemp,
  open,
  readdir,
  readFile,
  rm,
  stat,
  symlink,
  writeFile,
} from "fs/promises";

const CLI_PATH = join(import.meta.dir, "..", "src", "entry.ts");

const FAKE_TOKEN = "phk_fake_secret_0123456789";

const VALID_CONFIG = {
  environments: {
    production: { url: "http://127.0.0.1:1", token: FAKE_TOKEN },
  },
  default_environment: "production",
};

/** Runs ph against a config directory; there is no default, so no test can reach the real one. */
async function runCli(
  configDir: string,
  args: string[],
): Promise<{ stdout: string; stderr: string; exitCode: number }> {
  const proc = Bun.spawn(["bun", "run", CLI_PATH, ...args], {
    stdin: "ignore",
    stdout: "pipe",
    stderr: "pipe",
    env: { ...process.env, PH_CONFIG_PATH: configDir },
  });
  const [stdout, stderr] = await Promise.all([
    new Response(proc.stdout as ReadableStream).text(),
    new Response(proc.stderr as ReadableStream).text(),
  ]);
  return { stdout, stderr, exitCode: await proc.exited };
}

async function modeOf(path: string): Promise<number> {
  return (await stat(path)).mode & 0o777;
}

/** What `run` prints, by stream. */
async function capture(
  run: () => Promise<unknown>,
): Promise<{ stdout: string; stderr: string }> {
  const out = { stdout: "", stderr: "" };
  const spies = (["stdout", "stderr"] as const).map((name) =>
    spyOn(process[name], "write").mockImplementation((chunk) => {
      out[name] += String(chunk);
      return true;
    }),
  );
  try {
    await run();
  } finally {
    for (const spy of spies) spy.mockRestore();
  }
  return out;
}

describe("config", () => {
  let tmpDir: string;
  let originalEnv: string | undefined;

  beforeEach(async () => {
    tmpDir = await mkdtemp(join(tmpdir(), "ph-test-"));
    originalEnv = process.env.PH_CONFIG_PATH;
    process.env.PH_CONFIG_PATH = tmpDir;
  });

  afterEach(async () => {
    if (originalEnv !== undefined) {
      process.env.PH_CONFIG_PATH = originalEnv;
    } else {
      delete process.env.PH_CONFIG_PATH;
    }
    await rm(tmpDir, { recursive: true, force: true });
  });

  test("readConfig returns defaults when no config file exists", async () => {
    const config = await readConfig();
    expect(config.default_environment).toBe("production");
    expect(config.environments).toEqual({});
  });

  test("writeConfig and readConfig roundtrip", async () => {
    const config = {
      environments: {
        production: {
          url: "https://api.psychichomily.com",
          token: "phk_test123",
        },
        local: {
          url: "http://localhost:8080",
          token: "phk_local456",
        },
      },
      default_environment: "production",
    };

    await writeConfig(config);
    const read = await readConfig();

    expect(read.default_environment).toBe("production");
    expect(read.environments.production.url).toBe(
      "https://api.psychichomily.com",
    );
    expect(read.environments.production.token).toBe("phk_test123");
    expect(read.environments.local.url).toBe("http://localhost:8080");
    expect(read.environments.local.token).toBe("phk_local456");
  });

  describe("a config file that cannot be used", () => {
    // The parser quotes a bare word in its message, so this file would put the
    // token on screen if that message were passed on.
    const CORRUPT = `{"environments": {"production": {"token": ${FAKE_TOKEN}`;

    const commands: [string, string[]][] = [
      ["init", ["init", "--url", "http://127.0.0.1:1", "--token", "phk_new"]],
      ["config show", ["config", "show"]],
      ["config set", ["config", "set", "default_environment", "production"]],
      ["status", ["status"]],
      ["search", ["search", "artist", "x"]],
      ["sources run --json", ["sources", "run", "--stale", "1", "--json"]],
    ];

    test.each(commands)(
      "%s exits 1 with the path and reason, leaving the file unchanged",
      async (_name: string, args: string[]) => {
        const path = join(tmpDir, "config.json");
        await writeFile(path, CORRUPT, { mode: 0o600 });

        const { stdout, stderr, exitCode } = await runCli(tmpDir, args);

        expect(exitCode).toBe(1);
        expect(stderr).toContain(path);
        expect(stderr).toContain("is not valid JSON");
        expect(stderr).not.toContain("Testing connection");
        expect(stdout + stderr).not.toContain("phk_fake");
        expect(await readFile(path, "utf8")).toBe(CORRUPT);
        expect(await readdir(tmpDir)).toEqual(["config.json"]);
      },
    );

    const contents: [string, string | Uint8Array, string][] = [
      ["an empty file", "", "is empty"],
      ["a truncated file", JSON.stringify(VALID_CONFIG).slice(0, -5), "is not valid JSON"],
      ["bytes that are not UTF-8", new Uint8Array([0x22, 0xff, 0x22]), "is not valid JSON"],
      ["null", "null", 'has no "environments" object'],
      ["an object without environments", "{}", 'has no "environments" object'],
      ["environments as a list", '{"environments": []}', 'has no "environments" object'],
    ];

    test.each(contents)("rejects %s", async (_name: string, content: string | Uint8Array, reason: string) => {
      await writeFile(join(tmpDir, "config.json"), content);
      await expect(loadConfig()).rejects.toThrow(reason);
    });

    test("rejects a path that is there but cannot be read", async () => {
      await mkdir(join(tmpDir, "config.json"));
      await expect(loadConfig()).rejects.toThrow("cannot be read (EISDIR)");
    });

    test("rejects a symlink to a missing file, on read and on write", async () => {
      const path = join(tmpDir, "config.json");
      await symlink(join(tmpDir, "elsewhere.json"), path);

      await expect(loadConfig()).rejects.toThrow("symlink");
      await expect(writeConfig(VALID_CONFIG)).rejects.toThrow("symlink");
      expect(await readdir(tmpDir)).toEqual(["config.json"]);
    });
  });

  describe("writing", () => {
    test("creates the directory 0700 and the file 0600, whatever the umask", async () => {
      const dir = join(tmpDir, "new");
      process.env.PH_CONFIG_PATH = dir;
      const umask = process.umask(0);
      try {
        await writeConfig(VALID_CONFIG);
      } finally {
        process.umask(umask);
      }
      expect(await modeOf(dir)).toBe(0o700);
      expect(await modeOf(join(dir, "config.json"))).toBe(0o600);
      expect(await readdir(dir)).toEqual(["config.json"]);
    });

    test("replaces the old file whole instead of writing into it", async () => {
      const path = join(tmpDir, "config.json");
      await writeFile(path, "old content");
      await chmod(path, 0o644);
      const old = await open(path, "r");
      try {
        await writeConfig(VALID_CONFIG);
        expect(await old.readFile("utf8")).toBe("old content");
      } finally {
        await old.close();
      }
      expect(await loadConfig()).toEqual(VALID_CONFIG);
      expect(await modeOf(path)).toBe(0o600);
    });

    test("refuses to replace another user's file", async () => {
      const path = join(tmpDir, "config.json");
      await writeFile(path, "{}");
      const { uid } = await stat(path);
      const getuid = spyOn(process, "getuid").mockReturnValue(uid + 1);
      try {
        await expect(writeConfig(VALID_CONFIG)).rejects.toThrow(
          "belongs to another user",
        );
      } finally {
        getuid.mockRestore();
      }
      expect(await readFile(path, "utf8")).toBe("{}");
      expect(await readdir(tmpDir)).toEqual(["config.json"]);
    });

    test("removes its temporary file when the write fails", async () => {
      // A file cannot be renamed over a directory.
      await mkdir(join(tmpDir, "config.json"));
      await expect(writeConfig(VALID_CONFIG)).rejects.toThrow(
        `Could not write config file ${join(tmpDir, "config.json")}`,
      );
      expect(await readdir(tmpDir)).toEqual(["config.json"]);
    });

    test("replaces the file a symlink points to and keeps the link", async () => {
      const targetDir = join(tmpDir, "dotfiles");
      const target = join(targetDir, "ph.json");
      const link = join(tmpDir, "config.json");
      await mkdir(targetDir);
      await writeFile(target, "{}");
      await symlink(target, link);

      await writeConfig(VALID_CONFIG);

      expect((await lstat(link)).isSymbolicLink()).toBe(true);
      expect(JSON.parse(await readFile(target, "utf8"))).toEqual(VALID_CONFIG);
      expect(await modeOf(target)).toBe(0o600);
      expect(await readdir(targetDir)).toEqual(["ph.json"]);
    });
  });

  describe("the permission warning", () => {
    async function writeWithMode(mode: number): Promise<string> {
      const path = join(tmpDir, "config.json");
      await writeFile(path, JSON.stringify(VALID_CONFIG));
      await chmod(path, mode);
      return path;
    }

    test.each([0o644, 0o640, 0o604, 0o622])(
      "goes to stderr only, for mode %o, and changes nothing",
      async (mode: number) => {
        const path = await writeWithMode(mode);
        const { stdout, stderr } = await capture(readConfig);
        expect(stderr).toContain(`chmod 600 ${path}`);
        expect(stderr.trim().split("\n")).toHaveLength(1);
        expect(stderr).not.toContain("phk_");
        expect(stdout).toBe("");
        expect(await modeOf(path)).toBe(mode);
      },
    );

    test("is absent for an owner-only file and for a missing one", async () => {
      expect(await capture(readConfig)).toEqual({ stdout: "", stderr: "" });
      await writeWithMode(0o600);
      expect(await capture(readConfig)).toEqual({ stdout: "", stderr: "" });
    });

    test("quotes a path the shell would split", async () => {
      const dir = join(tmpDir, "it's here");
      await mkdir(dir);
      process.env.PH_CONFIG_PATH = dir;
      await writeFile(join(dir, "config.json"), JSON.stringify(VALID_CONFIG));
      await chmod(join(dir, "config.json"), 0o644);
      const { stderr } = await capture(readConfig);
      expect(stderr).toContain(`chmod 600 '${tmpDir}/it'\\''s here/config.json'`);
    });
  });

  test("init keeps every other environment, even one saved while it runs, and makes the file owner-only", async () => {
    const path = join(tmpDir, "config.json");
    await writeFile(path, JSON.stringify(VALID_CONFIG));
    await chmod(path, 0o644);
    const stage = { url: "http://127.0.0.1:1", token: "phk_stage" };
    const withStage = {
      ...VALID_CONFIG,
      environments: { ...VALID_CONFIG.environments, stage },
    };
    // Each network call stands in for another ph process saving "stage".
    const fetchSpy = spyOn(globalThis, "fetch").mockImplementation((async () => {
      await writeFile(path, JSON.stringify(withStage));
      return Response.json({
        success: true,
        user: { id: 1, username: "tester", is_admin: true },
      });
    }) as unknown as typeof fetch);
    try {
      await capture(() =>
        runInit({ url: "http://127.0.0.1:1", token: "phk_new", name: "local" }),
      );
    } finally {
      fetchSpy.mockRestore();
    }
    expect(await loadConfig()).toEqual({
      ...VALID_CONFIG,
      environments: {
        ...withStage.environments,
        local: { url: "http://127.0.0.1:1", token: "phk_new" },
      },
    });
    expect(await modeOf(path)).toBe(0o600);
  });

  test("resolveEnvironment returns the default environment", () => {
    const config = {
      environments: {
        production: {
          url: "https://api.psychichomily.com",
          token: "phk_test",
        },
      },
      default_environment: "production",
    };

    const result = resolveEnvironment(config);
    expect(result).not.toBeNull();
    expect(result!.name).toBe("production");
    expect(result!.env.url).toBe("https://api.psychichomily.com");
  });

  test("resolveEnvironment uses override when provided", () => {
    const config = {
      environments: {
        production: {
          url: "https://api.psychichomily.com",
          token: "phk_prod",
        },
        local: { url: "http://localhost:8080", token: "phk_local" },
      },
      default_environment: "production",
    };

    const result = resolveEnvironment(config, "local");
    expect(result).not.toBeNull();
    expect(result!.name).toBe("local");
    expect(result!.env.url).toBe("http://localhost:8080");
  });

  test("resolveEnvironment returns null for unknown environment", () => {
    const config = {
      environments: {
        production: {
          url: "https://api.psychichomily.com",
          token: "phk_test",
        },
      },
      default_environment: "production",
    };

    const result = resolveEnvironment(config, "staging");
    expect(result).toBeNull();
  });

  describe("suggestEnvironment", () => {
    const configured = ["local", "stage", "production"];

    test("suggests stage for staging (edit distance 3, not a substring)", () => {
      // The PSY-975 motivating case. "staging" does NOT contain "stage"
      // (s-t-a-g-i-n-g), so this is caught by the edit-distance fallback at
      // distance 3 (drop "ing", substitute to "e") — which is why the
      // threshold is 3, not 2.
      expect(suggestEnvironment("staging", configured)).toBe("stage");
    });

    test("suggests the substring match for prod -> production", () => {
      // "production" starts with "prod", so this hits the substring branch.
      expect(suggestEnvironment("prod", configured)).toBe("production");
    });

    test("suggests the nearest name by edit distance for a small typo", () => {
      // "stge" contains no configured name as a substring, so this exercises
      // the Levenshtein fallback (distance 1) rather than the substring branch.
      expect(suggestEnvironment("stge", configured)).toBe("stage");
    });

    test("returns null when nothing is close enough", () => {
      expect(suggestEnvironment("xyzzy", configured)).toBeNull();
    });

    test("returns null for an empty configured list", () => {
      expect(suggestEnvironment("stage", [])).toBeNull();
    });

    test("returns null for empty input (does not spuriously match)", () => {
      // Every string contains "", so without the guard the substring check
      // would return the first configured name for empty input.
      expect(suggestEnvironment("", configured)).toBeNull();
    });

    test("ignores an empty-string configured name", () => {
      // A hand-edited config with a "" env key must not become the suggestion
      // (target.includes("") is always true).
      expect(suggestEnvironment("stage", ["", "stage"])).toBe("stage");
    });
  });
});
