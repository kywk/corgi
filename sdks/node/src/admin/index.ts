export { CorgiAdminClient } from "./client.js";
export { CorgiApiError } from "../errors.js";
export { StaticTokenProvider, type TokenProvider } from "../auth.js";
export type {
  CorgiAdminClientOptions,
  AdminRequestOptions,
  LoginWithTokenOptions,
  AdminActor,
  RoleAssignmentScope,
  RoleAssignment,
  AdminWorkspaceSummary,
  AdminSession,
  ConsumerAction,
  ConsumerConfig,
  PutConsumerRequest,
  KeyEnvironment,
  KeyStatus,
  KeyHandoverState,
  ProjectKey,
  IssuedProjectKey,
  CreateKeyRequest,
  UpdateKeyRequest,
  RotateKeyRequest,
  ClaimKeyRequest,
  KeyRequestStatus,
  KeyRequest,
  CreateKeyRequestInput,
  ListKeyRequestsQuery,
} from "./types.js";
