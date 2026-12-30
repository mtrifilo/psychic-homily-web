/**
 * `ph venue twins`: list pairs of stored venues that may be one room, for an
 * admin to look at. It writes nothing: most rooms that share an address are
 * different rooms, so which pairs to merge is a person's decision.
 */
import { APIClient } from "../lib/api";
import * as display from "../lib/display";
import { lookup } from "../lib/lookup";
import { printable, printableJSON } from "../lib/radio";
import type { EnvironmentConfig } from "../lib/types";
import { placeLabel } from "../lib/venueMatch";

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

/** What each reason is headed by. The API lists the pairs by reason, surest first. */
const HEADINGS: Record<string, string> = {
  same_name: "Same city and the same name, spelled differently",
  same_address: "Same address under another name (often two rooms of one building)",
  similar_name: "Same place and a similar name",
  same_name_other_city: "Same name in another city of the state",
  same_address_other_city: "Same address under another name and city of the state",
};

function venueLine(v: TwinVenue): string {
  const facts = [
    placeLabel(v),
    v.address || "no address",
    `${v.show_count} show${v.show_count === 1 ? "" : "s"}`,
    v.verified ? "verified" : "not verified",
    ...(v.has_calendar_source ? ["calendar registered"] : []),
  ];
  return printable(`${v.id}  ${v.name} | ${facts.join(" | ")}`);
}

/** The report as text, one block per pair under a heading per reason. */
export function twinReport(pairs: TwinPair[]): string {
  return [...Map.groupBy(pairs, (p) => p.reason)]
    .map(([reason, found]) => {
      const blocks = found.map((p) => `\n  ${venueLine(p.first)}\n  ${venueLine(p.second)}`);
      return [`${HEADINGS[reason] ?? printable(reason)}: ${found.length}`, ...blocks].join("\n");
    })
    .join("\n\n");
}

export async function runVenueTwins(env: EnvironmentConfig, opts: { json?: boolean }): Promise<void> {
  const client = new APIClient(env);
  const { pairs } = await lookup("the possible venue twins", () =>
    client.get<{ pairs: TwinPair[] }>("/admin/venues/possible-twins"),
  );
  if (opts.json) {
    console.log(printableJSON(pairs));
    return;
  }
  if (pairs.length === 0) {
    display.success("No possible venue twins");
    return;
  }
  console.log(twinReport(pairs));
}
