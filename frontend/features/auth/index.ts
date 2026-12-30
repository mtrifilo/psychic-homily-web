// Public API for the auth feature module

// Types
export type {
  ProfileVisibility,
  PrivacyLevel,
  UserTier,
  PrivacySettings,
  ContributionStats,
  PublicProfileResponse,
  ContributionEntry,
  ContributionsResponse,
  ProfileSectionResponse,
  ProfileSectionsResponse,
  CreateSectionInput,
  UpdateSectionInput,
  UpdateVisibilityInput,
  UpdatePrivacyInput,
  PercentileRanking,
  PercentileRankings,
  APIToken,
  ActivityDay,
  ActivityHeatmapResponse,
  FollowingEntity,
  FollowingTypeGroup,
  ProfileFollowingType,
  UserFollowingByType,
  AuthoredFieldNote,
  UserFieldNotesResponse,
  AdvancementRequirementId,
  AdvancementRequirement,
  AdvancementProgress,
} from './types'

// Hooks — Auth
export {
  useLogin,
  useRegister,
  useLogout,
  useProfile,
  useUpdateProfile,
  useRenewSession,
  useIsAuthenticated,
  useSendVerificationEmail,
  useConfirmVerification,
  useChangePassword,
  useSetPassword,
  useSignOutEverywhereElse,
  useSendMagicLink,
  useVerifyMagicLink,
  useRequestPasswordReset,
  useSendOwnPasswordReset,
  useCheckPasswordReset,
  useCompletePasswordReset,
  useDeletionSummary,
  useDeleteAccount,
  useExportData,
  useOAuthAccounts,
  useStartOAuthLink,
  useUnlinkOAuthAccount,
  usePasskeyCredentials,
  useDeletePasskey,
  type PasskeyCredential,
  useRecoverAccount,
  useRequestAccountRecovery,
  useConfirmAccountRecovery,
  useGenerateCLIToken,
  useAPITokens,
  useCreateAPIToken,
  useRevokeAPIToken,
} from './hooks'

// Hooks — Calendar Feed
export { useCalendarFeedStatus } from './hooks'

// Hooks — WebAuthn capability
export { useWebAuthnSupport } from './hooks'

// Hooks — Favorite Cities
export { useSetFavoriteCities } from './hooks'

// Hooks — Chart defaults (PSY-1423)
export { useSetChartDefaults } from './hooks'
export type { ChartDefaults } from './hooks'

// Hooks — Tier-change / edit-review email preferences (PSY-756 / PSY-807)
export { useSetTierEditNotificationPreference } from './hooks'
export type { TierEditNotificationUpdate } from './hooks'

// Hooks — Contributor Profile
export {
  usePublicProfile,
  usePublicContributions,
  useActivityHeatmap,
  usePercentileRankings,
  useUserFollowingSummary,
  useUserFollowingExpanded,
  PROFILE_FOLLOWING_SUMMARY_NAMES,
  useUserFieldNotes,
  useOwnContributorProfile,
  useOwnContributions,
  useOwnSections,
  useAdvancementProgress,
  useUpdateVisibility,
  useUpdatePrivacy,
  useCreateSection,
  useUpdateSection,
  useDeleteSection,
} from './hooks'

// Components
export {
  LoginPromptDialog,
  PasskeyRegisterButton,
  SignInPrompt,
} from './components'

// Components — Account settings (sole consumer: app/profile)
export { SettingsPanel } from './components/settings'
