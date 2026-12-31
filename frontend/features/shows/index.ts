// Public API for the shows feature module

// API (endpoints + query keys)
export { showEndpoints, showQueryKeys } from './api'

// Types
export type {
  ShowArtistSocials,
  ShowArtistLabel,
  SetType,
  ArtistResponse,
  ShowTextAct,
  VenueResponse,
  ShowStatus,
  ShowResponse,
  OrphanedArtist,
  CursorPaginationMeta,
  UpcomingShowsResponse,
  PendingShowFilterOptions,
  PendingShowsResponse,
  RejectedShowsResponse,
  ApproveShowRequest,
  RejectShowRequest,
  RejectionCategory,
  BatchShowError,
  BatchApproveResponse,
  BatchRejectResponse,
  SavedShowResponse,
  SavedShowsListResponse,
  SaveShowResponse,
  MySubmissionsResponse,
  ShowCity,
  ShowCitiesResponse,
  ShowReportType,
  ShowReportStatus,
  ShowReportShowInfo,
  ShowReportResponse,
  CreateShowReportRequest,
  MyShowReportResponse,
  ShowReportsListResponse,
  AdminReportActionRequest,
  ResolveReportRequest,
  CalendarTokenStatusResponse,
  CalendarTokenCreateResponse,
  CalendarTokenDeleteResponse,
  CalendarFeedStatusResponse,
  ForgetCalendarFeedReadResponse,
  ShowSaveCount,
  SaveCountEntry,
  BatchSaveCountsResponse,
  ShowsCalendarResponse,
  ShowMonthsResponse,
  ShowMonthCount,
} from './types'

// Hooks
export {
  useUpcomingShows,
  useShowsCalendar,
  useShowMonths,
  useShow,
  useShowCities,
} from './hooks'

export { useShowDelete } from './hooks'
export { useShowExtraction } from './hooks'

export {
  type ExportShowData,
  type VenueMatchResult,
  type ArtistMatchResult,
  type ImportPreviewResponse,
  useShowImportPreview,
  useShowImportConfirm,
} from './hooks'

export { useShowMakePrivate } from './hooks'
export { useShowPublish } from './hooks'
export { useSetShowReminders } from './hooks'

export { useMyShowReport, useReportShow } from './hooks'

export { type ShowSubmission, useShowSubmit } from './hooks'

export { useShowUnpublish } from './hooks'

export {
  type ShowUpdateVenue,
  type ShowUpdateArtist,
  type ShowUpdate,
  type ShowUpdateResponse,
  useShowUpdate,
  useRefreshAfterShowUpdate,
} from './hooks'

export {
  SAVED_SHOWS_COLLAPSED_COUNT,
  SAVED_SHOWS_PAGE_SIZE,
  useInfiniteSavedShows,
  useSavedShows,
  useSaveShow,
  useUnsaveShow,
  useSaveShowToggle,
  useShowSaveCount,
  useShowSaveCountBatch,
} from './hooks'

export { useMySubmissions } from './hooks'

// Utilities
export {
  dedupVenueShows,
  showTimingInput,
  splitBill,
} from './utils'

// Components
// ShowDetail is deliberately absent — see the note in ./components/index.ts.
export {
  ShowCard,
  ShowForm,
  ShowList,
  ShowListSkeleton,
  HomeShowList,
  DeleteShowDialog,
  PublishShowDialog,
  UnpublishShowDialog,
  MakePrivateDialog,
  ExportShowButton,
  ReportShowButton,
  ReportShowDialog,
  ShowStatusBadge,
  ShowSubmissionsConsole,
  ShowSubmissionsLoading,
  CompactShowRow,
  AIFormFiller,
  SHOW_LIST_FEATURE_POLICY,
} from './components'

export type {
  ShowCardDensity,
  ShowCardProps,
  ShowListContext,
  ShowListFeaturePolicy,
} from './components'
