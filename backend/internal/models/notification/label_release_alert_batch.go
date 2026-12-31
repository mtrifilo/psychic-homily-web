package notification

// LabelReleaseAlertsDisableFlag is the kill switch for the followed-label
// roundup: accrual when a label is put on a release, and the flush poller that
// delivers.
//
// Spelled once, here in models, because both halves read it from different
// packages (services/catalog accrues, services/notification delivers). Gating
// only the flush would accrue rows that fan out in one burst when the flag
// clears. Separate from ArtistReleaseAlertsDisableFlag, so stopping one roundup
// leaves the other running.
const LabelReleaseAlertsDisableFlag = "DISABLE_LABEL_RELEASE_ALERTS"
