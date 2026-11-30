/**
 * Typed fetch wrappers for the REST contract (rest-api.md and each later feature's amendments),
 * which is the source of truth for every URL shape, JSON shape and error code used here. The
 * wrappers live one module per area; this entry re-exports them as one module. Each app wraps it
 * once with its own `setRequestHooks`, and its code and tests use that wrapper.
 *
 * Base URL defaults to `import.meta.env.VITE_API_BASE_URL` (the app's `.env.development`)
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
  setRequestHooks,
} from './core'
export type { SessionRefreshHandlers, ImapioReporter, ConnectionReport, ConnectionReporter, RequestHooks } from './core'
export {
  listFolders,
  createFolder,
  renameFolder,
  deleteFolder,
  subscribeFolder,
  unsubscribeFolder,
} from './folders'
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
} from './messages'
export {
  sendMessage,
  saveDraft,
  replaceDraft,
  deleteDraft,
  fetchCorrespondents,
} from './compose'
export type { OutgoingComposeMessage } from './compose'
export {
  scheduleMessage,
  listScheduled,
  sendScheduledNow,
  cancelScheduled,
} from './scheduled'
export {
  fetchBodyPartUrl,
  messagePartUrl,
  fetchStructure,
  fetchMessagePart,
  downloadAuthorizedFile,
} from './parts'
export type { ReadRequestOptions, FetchedPart } from './parts'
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
} from './sieve'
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
} from './auth'
export type { VerifyAction, VerifyMethod, VerifyOptions, Invitation, InvitationList, PasswordStatus } from './auth'
export {
  listAccounts,
  addAccount,
  addAccountByEmail,
  removeAccount,
  updateAccountCredentials,
  updateAccountPassword,
} from './accounts'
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
} from './settings'
export {
  getContactsSource,
  listContacts,
  addContact,
  updateContact,
  deleteContact,
  importContacts,
  exportContacts,
} from './contacts'
export {
  getPushKey,
  putPushDevice,
  deletePushDevice,
} from './push'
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
} from './assistants'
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
} from './admin'
