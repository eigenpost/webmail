/**
 * Typed fetch wrappers for the REST contract (rest-api.md and each later feature's amendments),
 * which is the source of truth for every URL shape, JSON shape and error code used here. The
 * wrappers live in `./api/`, one module per area; this entry re-exports them so callers and
 * `vi.mock('@/lib/api')` see one module.
 *
 * Base URL defaults to `import.meta.env.VITE_API_BASE_URL` (see frontend/.env.development)
 * but can be overridden per-call, primarily for tests.
 */
export {
  DEFAULT_BASE_URL,
  ApiError,
  setAccessToken,
  getAccessToken,
  setSessionRefreshHandlers,
  authorizedFetch,
  setImapioReporter,
  reportImapio,
  setConnectionReporter,
  refreshAccessToken,
  throwApiError,
  getSession,
} from './api/core'
export type { SessionRefreshHandlers, ImapioReporter, ConnectionReport, ConnectionReporter } from './api/core'
export {
  listFolders,
  createFolder,
  renameFolder,
  deleteFolder,
  subscribeFolder,
  unsubscribeFolder,
} from './api/folders'
export {
  isUidValidityChanged,
  isUidValidityChangedResult,
  setMessageFlags,
  moveMessage,
  copyMessage,
  permanentlyDeleteMessage,
  deleteAll,
  moveUids,
  ensureSpecialFolder,
  markAllRead,
  setFlagsUids,
  listMessages,
  listConversations,
  fetchConversation,
  LIST_BY_UID_MAX,
  listMessagesByUid,
  fetchPreviews,
  searchMessages,
  BULK_ACTION_MAX_TARGETS,
  bulkMessageAction,
} from './api/messages'
export {
  sendMessage,
  saveDraft,
  replaceDraft,
  deleteDraft,
  fetchCorrespondents,
} from './api/compose'
export type { OutgoingComposeMessage } from './api/compose'
export {
  scheduleMessage,
  listScheduled,
  sendScheduledNow,
  cancelScheduled,
} from './api/scheduled'
export {
  fetchBodyPartUrl,
  messagePartUrl,
  fetchStructure,
  fetchMessagePart,
  downloadAuthorizedFile,
} from './api/parts'
export type { ReadRequestOptions, FetchedPart } from './api/parts'
export {
  DEACTIVATE_ALL_SCRIPT_NAME,
  getAutoReply,
  saveAutoReply,
  getFilters,
  putFilters,
  activateFilters,
  listScripts,
  getScript,
  putScript,
  deleteScript,
  activateScript,
} from './api/sieve'
export {
  login,
  completeTwoFactorLogin,
  logout,
  enrollTwoFactor,
  verifyTwoFactor,
  getVerifyOptions,
  sendVerificationCode,
  verifyAction,
  getAuthOptions,
  matchProvider,
  providerStartUrl,
  requestPasswordReset,
  resetPassword,
  confirmRecoveryAddress,
  getRecoveryAddress,
  setRecoveryAddress,
  acceptInvitation,
  listInvitations,
  createInvitation,
  resendInvitation,
  cancelInvitation,
  getPasswordStatus,
  getPasswordChangeSupport,
  changePassword,
  disableTwoFactor,
  regenerateRecoveryCodes,
  adminDisableTwoFactor,
  listRecoveryActions,
} from './api/auth'
export type { VerifyAction, VerifyMethod, VerifyOptions, Invitation, InvitationList, PasswordStatus } from './api/auth'
export {
  listAccounts,
  addAccount,
  addAccountByEmail,
  removeAccount,
  updateAccountCredentials,
  updateAccountPassword,
} from './api/accounts'
export {
  listSignatures,
  createSignature,
  updateSignature,
  deleteSignature,
  setSignatureDefaults,
  listTrustedSenders,
  trustSender,
  untrustSender,
  getPreferences,
  patchPreferences,
} from './api/settings'
export {
  getContactsSource,
  listContacts,
  addContact,
  updateContact,
  deleteContact,
  importContacts,
  exportContacts,
} from './api/contacts'
export {
  getPushKey,
  putPushDevice,
  deletePushDevice,
} from './api/push'
export {
  listAssistants,
  createAssistant,
  updateAssistant,
  revokeAssistant,
  deleteAssistant,
  listAssistantActivity,
  getConsentRequest,
  approveConsentRequest,
  denyConsentRequest,
} from './api/assistants'
export {
  listDomains,
  addDomain,
  removeDomain,
  getDomainRecords,
  listMailboxes,
  addMailbox,
  inviteMailbox,
  setMailboxPassword,
  setMailboxDisabled,
  deleteMailbox,
  addMailboxAddress,
  removeMailboxAddress,
  listAliases,
  addAlias,
  updateAlias,
  deleteAlias,
  getBrand,
  putBrand,
  deleteBrand,
  listProviders,
  testProvider,
  putProvider,
  deleteProvider,
} from './api/admin'
