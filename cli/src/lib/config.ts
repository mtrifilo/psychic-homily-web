import { randomBytes } from "crypto";
import { lstat, mkdir, open, realpath, rename, rm, stat } from "fs/promises";
import { homedir } from "os";
import { dirname, join } from "path";
import * as display from "./display";
import type { EnvironmentConfig, PHConfig } from "./types";

const OWNER_ONLY_DIR = 0o700;
const OWNER_ONLY_FILE = 0o600;
const OPEN_TO_OTHERS = 0o066;

/** A fresh object every time: callers add environments to what they are given. */
function defaultConfig(): PHConfig {
  return { environments: {}, default_environment: "production" };
}

function getConfigDir(): string {
  return process.env.PH_CONFIG_PATH || join(homedir(), ".psychic-homily");
}

function getConfigFile(): string {
  return join(getConfigDir(), "config.json");
}

/**
 * Read the config file for a command, warning on stderr when other local users
 * can read it, or change it and so redirect where a token is sent. Only the
 * file's own mode is checked, not its directory's. Returns defaults if there is no file; throws if there is one
 * that cannot be used (see loadConfig).
 */
export async function readConfig(): Promise<PHConfig> {
  const { config, mode } = await loadConfigFile();
  if (mode !== null && mode & OPEN_TO_OTHERS) {
    const path = getConfigFile();
    display.warn(
      `Config file ${path} holds API tokens and is open to other users ` +
        `(mode ${mode.toString(8).padStart(4, "0")}). Fix: chmod 600 ${shellQuote(path)}`,
    );
  }
  return config;
}

/**
 * Read the config file without the permission warning.
 *
 * Only a file that is not there yields defaults. Any other failure throws,
 * because a caller that saves what it was given would replace every stored
 * token with those defaults.
 */
export async function loadConfig(): Promise<PHConfig> {
  return (await loadConfigFile()).config;
}

async function loadConfigFile(): Promise<{
  config: PHConfig;
  mode: number | null;
}> {
  const path = getConfigFile();
  let bytes: Uint8Array;
  let mode: number;
  try {
    const file = await open(path, "r");
    try {
      mode = (await file.stat()).mode & 0o777;
      bytes = await file.readFile();
    } finally {
      await file.close();
    }
  } catch (err) {
    if (errorCode(err) === "ENOENT" && !(await isSymlink(path))) {
      return { config: defaultConfig(), mode: null };
    }
    throw unusable(
      path,
      errorCode(err) === "ENOENT"
        ? "is a symlink to a file that does not exist"
        : `cannot be read (${errorCode(err)})`,
    );
  }
  return { config: parseConfig(path, bytes), mode };
}

/**
 * Checks the outer shape only. One damaged environment entry does not make the
 * file unusable, so `ph init` can still replace that entry and keep the rest.
 */
function parseConfig(path: string, bytes: Uint8Array): PHConfig {
  let parsed: unknown;
  try {
    parsed = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  } catch {
    // The parser's own message can quote the file, and so a token: drop it.
    throw unusable(path, bytes.length === 0 ? "is empty" : "is not valid JSON");
  }
  if (!isPlainObject(parsed) || !isPlainObject(parsed.environments)) {
    throw unusable(path, 'has no "environments" object');
  }
  return parsed as unknown as PHConfig;
}

/** An error about the config file, already worded for the person running ph. */
class ConfigFileError extends Error {}

/** `reason` must never hold file content: it is printed. */
function unusable(path: string, reason: string): ConfigFileError {
  return new ConfigFileError(
    `Config file ${path} ${reason}. Fix it or move it away; not overwriting it.`,
  );
}

/**
 * Write the config file, readable by its owner only, creating the directory if
 * needed. An existing directory keeps its mode, since PH_CONFIG_PATH can name
 * one that is not ours.
 *
 * The content goes to a new file beside the config, renamed over it once
 * complete, so a reader or a crash sees the old file or the new one and never
 * part of one. When the config is a symlink, the file it points to is replaced
 * and the link stays.
 */
export async function writeConfig(config: PHConfig): Promise<void> {
  try {
    await replaceConfigFile(config);
  } catch (err) {
    if (err instanceof ConfigFileError) throw err;
    throw new ConfigFileError(
      `Could not write config file ${getConfigFile()}; it is unchanged. ` +
        (err as Error).message,
    );
  }
}

async function replaceConfigFile(config: PHConfig): Promise<void> {
  await mkdir(getConfigDir(), { recursive: true, mode: OWNER_ONLY_DIR });
  const target = await resolveWriteTarget(getConfigFile());
  await assertOwnFile(target);
  const temp = join(
    dirname(target),
    `.config.json.${randomBytes(8).toString("hex")}.tmp`,
  );
  // "wx" refuses an existing path, so the mode here always applies.
  const file = await open(temp, "wx", OWNER_ONLY_FILE);
  try {
    try {
      await file.writeFile(JSON.stringify(config, null, 2) + "\n");
      // Without this a power loss can leave the rename on disk but not the data.
      await file.sync();
    } finally {
      await file.close();
    }
    await rename(temp, target);
  } catch (err) {
    // The write's own failure is the one to report, not a failed clean-up.
    await rm(temp, { force: true }).catch(() => {});
    throw err;
  }
}

async function resolveWriteTarget(path: string): Promise<string> {
  try {
    return await realpath(path);
  } catch (err) {
    if (errorCode(err) !== "ENOENT") throw err;
    if (await isSymlink(path)) {
      throw unusable(path, "is a symlink to a file that does not exist");
    }
    return path;
  }
}

/**
 * The rename installs a file owned by whoever runs ph. Over another user's file
 * (`sudo ph`, or a shared directory) that would shut its owner out of a 0600
 * config, so refuse.
 */
async function assertOwnFile(path: string): Promise<void> {
  let owner: number;
  try {
    owner = (await stat(path)).uid;
  } catch (err) {
    if (errorCode(err) === "ENOENT") return;
    throw err;
  }
  if (process.getuid && owner !== process.getuid()) {
    throw new ConfigFileError(
      `Config file ${path} belongs to another user (uid ${owner}). ` +
        "Run ph as that user, or change the file's owner; not overwriting it.",
    );
  }
}

async function isSymlink(path: string): Promise<boolean> {
  try {
    return (await lstat(path)).isSymbolicLink();
  } catch {
    return false;
  }
}

function errorCode(err: unknown): string {
  return (err as NodeJS.ErrnoException | null)?.code ?? "unknown error";
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function shellQuote(path: string): string {
  return /^[\w@%+=:,./-]+$/.test(path)
    ? path
    : `'${path.replaceAll("'", "'\\''")}'`;
}

/** Resolve which environment to use, applying the --env flag override. */
export function resolveEnvironment(
  config: PHConfig,
  envOverride?: string,
): { name: string; env: EnvironmentConfig } | null {
  const name = envOverride || config.default_environment;
  const env = config.environments[name];
  if (!env) return null;
  return { name, env };
}

/**
 * Suggest the configured environment name closest to a mistyped one, for
 * "did you mean" error hints. First tries a substring match where one name
 * contains the other (catches cases like `prod` -> `production`), then falls
 * back to the nearest name by edit distance — which is what catches cases like
 * `staging` -> `stage` (distance 3) that are NOT substrings of each other.
 * Returns null for empty input or when nothing is close enough.
 */
export function suggestEnvironment(
  input: string,
  configured: string[],
): string | null {
  const target = input.toLowerCase();
  // Guard empty input: every string contains "", so the substring check below
  // would otherwise spuriously "match" the first configured name.
  if (!target) return null;

  const substringMatch = configured.find((name) => {
    const lower = name.toLowerCase();
    // Skip empty configured names — "".includes/target.includes("") would
    // spuriously match every input (only reachable via a hand-edited config).
    return lower !== "" && (lower.includes(target) || target.includes(lower));
  });
  if (substringMatch) return substringMatch;

  let best: string | null = null;
  let bestDistance = Infinity;
  for (const name of configured) {
    const distance = levenshtein(target, name.toLowerCase());
    if (distance < bestDistance) {
      bestDistance = distance;
      best = name;
    }
  }
  // The threshold must be >= 3: the motivating case is `staging` -> `stage`,
  // which is distance 3 (drop "ing", substitute to "e") and is NOT a substring
  // match ("staging" does not contain "stage"). The substring branch above only
  // covers prefix/suffix cases like `prod` -> `production`. Keep it at 3 so the
  // tail typos still get a hint without suggesting wildly different names.
  return best !== null && bestDistance <= 3 ? best : null;
}

/** Levenshtein edit distance between two strings (single-row DP). */
function levenshtein(a: string, b: string): number {
  if (a === b) return 0;
  if (a.length === 0) return b.length;
  if (b.length === 0) return a.length;

  let prev = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 0; i < a.length; i++) {
    const curr = [i + 1];
    for (let j = 0; j < b.length; j++) {
      const cost = a[i] === b[j] ? 0 : 1;
      curr.push(Math.min(prev[j + 1] + 1, curr[j] + 1, prev[j] + cost));
    }
    prev = curr;
  }
  return prev[b.length];
}

/** Get the config file path (for display purposes). */
export function getConfigPath(): string {
  return getConfigFile();
}
