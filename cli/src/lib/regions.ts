/** Names of states, provinces and nations by their code, under the code of their country. */
export const STATES: Record<string, Record<string, string>> = {
  US: {
    al: "Alabama", ak: "Alaska", az: "Arizona", ar: "Arkansas", ca: "California", co: "Colorado",
    ct: "Connecticut", de: "Delaware", dc: "District of Columbia", fl: "Florida", ga: "Georgia",
    hi: "Hawaii", id: "Idaho", il: "Illinois", in: "Indiana", ia: "Iowa", ks: "Kansas",
    ky: "Kentucky", la: "Louisiana", me: "Maine", md: "Maryland", ma: "Massachusetts",
    mi: "Michigan", mn: "Minnesota", ms: "Mississippi", mo: "Missouri", mt: "Montana",
    ne: "Nebraska", nv: "Nevada", nh: "New Hampshire", nj: "New Jersey", nm: "New Mexico",
    ny: "New York", nc: "North Carolina", nd: "North Dakota", oh: "Ohio", ok: "Oklahoma",
    or: "Oregon", pa: "Pennsylvania", pr: "Puerto Rico", ri: "Rhode Island",
    sc: "South Carolina", sd: "South Dakota", tn: "Tennessee", tx: "Texas", ut: "Utah",
    vt: "Vermont", va: "Virginia", wa: "Washington", wv: "West Virginia", wi: "Wisconsin",
    wy: "Wyoming",
  },
  CA: {
    ab: "Alberta", bc: "British Columbia", mb: "Manitoba", nb: "New Brunswick",
    nl: "Newfoundland and Labrador", ns: "Nova Scotia", nt: "Northwest Territories",
    nu: "Nunavut", on: "Ontario", pe: "Prince Edward Island", qc: "Quebec",
    sk: "Saskatchewan", yt: "Yukon",
  },
  AU: {
    act: "Australian Capital Territory", nsw: "New South Wales", nt: "Northern Territory",
    qld: "Queensland", sa: "South Australia", tas: "Tasmania", vic: "Victoria",
    wa: "Western Australia",
  },
  GB: { eng: "England", sct: "Scotland", wls: "Wales", nir: "Northern Ireland" },
};
