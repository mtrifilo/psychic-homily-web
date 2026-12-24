// Public API for the tags feature module.
// Other features should import from '@/features/tags', not from internal paths.

export type {
  TagCategory,
  TagEntityType,
  TagListItem,
  TagDetailResponse,
  TagEnrichedDetailResponse,
  TagSummary,
  TagUserRef,
  TagContributor,
  EntityTag,
  TagAlias,
  TagListResponse,
  TagSearchResponse,
  EntityTagsResponse,
  TagAliasesResponse,
  TaggedEntityItem,
  TagEntitiesResponse,
} from './types'

export {
  TAG_CATEGORIES,
  DESCRIPTIVE_TAG_CATEGORIES,
  TAG_CATEGORY_CREW,
  isDescriptiveTagCategory,
  isGenreTagCategory,
  TAG_ENTITY_TYPES,
  TAG_SORT_OPTIONS,
  DEFAULT_TAG_SORT,
  getCategoryChipClasses,
  getCategoryTint,
  getTagChipClasses,
  categoryHasChipShape,
  canonicalTagCategory,
  getCategoryLabel,
} from './types'

export type { TagSortOption } from './types'

export {
  useTags,
  useSearchTags,
  useTag,
  useTagDetail,
  useEntityTags,
  useTagEntities,
  useAddTagToEntity,
  useRemoveTagFromEntity,
  useVoteOnTag,
  useRemoveTagVote,
} from './hooks'

// TagDetail is deliberately absent — see the note in ./components/index.ts.
export {
  EntityTagList,
  AddTagDialog,
  TagBrowse,
  TagOfficialIndicator,
  TagFacetPanel,
  TagFacetSheet,
  parseTagsParam,
  buildTagsParam,
} from './components'

export type {
  AddTagDialogProps,
  TagFacetPanelProps,
  TagFacetLayout,
  TagFacetSheetProps,
} from './components'
