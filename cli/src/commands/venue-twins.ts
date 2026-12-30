/**
 * `ph venue twins`: list pairs of stored venues that may be one room, for an
 * admin to look at. It writes nothing: most rooms that share an address are
 * different rooms, so which pairs to merge is a person's decision.
 */
import { APIClient } from "../lib/api";
import * as display from "../lib/display";
import { lookup } from "../lib/lookup";
import { printable } from "../lib/radio";
import type { EnvironmentConfig } from "../lib/types";

interface TwinVenue {
  id: number;
  name: string;
  city: string;
  state: string;
  address: string;
  verified: boolean;
  has_calendar_source: boolean;
  show_count: number;
}

interface TwinPair {
  reason: string;
  first: TwinVenue;
  second: TwinVenue;
}

/** What each reason is headed by, in the order they are printed. */
const REASONS: [reason: string, heading: string][] = [
  ["same_name", "Same place and the same name, spelled differently"],
  ["same_address", "Same address under another name (often two rooms of one building)"],
  ["similar_name", "Same place and a similar name"],
  ["same_name_other_city", "Same name in another city of the state"],
];

function venueLine(v: TwinVenue): string {
  const facts = [
    [v.city, v.state].filter(Boolean).join(", "),
    v.address || "no address",
    `${v.show_count} show${v.show_count === 1 ? "" : "s"}`,
    v.verified ? "verified" : "not verified",
    ...(v.has_calendar_source ? ["calendar registered"] : []),
  ];
  return printable(`${v.id}  ${v.name} | ${facts.join(" | ")}`);
}

/** The report as text, one block per pair under a heading per reason. */
export function twinReport(pairs: TwinPair[]): string {
  const known = new Set(REASONS.map(([reason]) => reason));
  const others = [...new Set(pairs.map((p) => p.reason))].filter((reason) => !known.has(reason));
  const sections = [...REASONS, ...others.map((reason): [string, string] => [reason, printable(reason)])];
  return sections
    .map(([reason, heading]) => ({ heading, found: pairs.filter((p) => p.reason === reason) }))
    .filter(({ found }) => found.length > 0)
    .map(({ heading, found }) =>
      [`${heading}: ${found.length}`, ...found.map((p) => `\n  ${venueLine(p.first)}\n  ${venueLine(p.second)}`)].join("\n"),
    )
    .join("\n\n");
}

export async function runVenueTwins(env: EnvironmentConfig, opts: { json?: boolean }): Promise<void> {
  const client = new APIClient(env);
  const { pairs } = await lookup("the possible venue twins", () =>
    client.get<{ pairs: TwinPair[] }>("/admin/venues/possible-twins"),
  );
  if (opts.json) {
    console.log(JSON.stringify(pairs, null, 2));
    return;
  }
  if (pairs.length === 0) {
    display.success("No possible venue twins");
    return;
  }
  console.log(twinReport(pairs));
}
