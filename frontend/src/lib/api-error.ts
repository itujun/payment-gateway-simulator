// Kode error dari backend (internal/apierror dan handler/http/error.go). Tipenya sengaja
// tidak tertutup: kode baru dari backend tetap diterima sebagai string, sedangkan kode
// yang sudah dikenal tetap muncul di autocomplete. Kode lain ditambah saat halamannya dibuat.
export const ErrorCode = {
  InvalidRequest: "INVALID_REQUEST",
  Unauthorized: "UNAUTHORIZED",
  Forbidden: "FORBIDDEN",
  AccountDisabled: "ACCOUNT_DISABLED",
  NotFound: "NOT_FOUND",
  RateLimited: "RATE_LIMITED",
  InternalError: "INTERNAL_ERROR",
  ServiceUnavailable: "SERVICE_UNAVAILABLE",
  InvalidRefreshToken: "INVALID_REFRESH_TOKEN",
  InvalidCredentials: "INVALID_CREDENTIALS",
  ValidationError: "VALIDATION_ERROR",
  EmailAlreadyExists: "EMAIL_ALREADY_EXISTS",
  PaymentGatewayError: "PAYMENT_GATEWAY_ERROR",
  BalanceLimitExceeded: "BALANCE_LIMIT_EXCEEDED",
  TopupNotFound: "TOPUP_NOT_FOUND",
  // Transfer (handler/http writeTransferError).
  RecipientNotFound: "RECIPIENT_NOT_FOUND",
  SelfTransfer: "SELF_TRANSFER",
  InsufficientBalance: "INSUFFICIENT_BALANCE",
  // Checkout invoice (handler/http getCheckout, writeCheckoutError).
  PaymentNotFound: "PAYMENT_NOT_FOUND",
  PaymentAlreadyPaid: "PAYMENT_ALREADY_PAID",
  PaymentExpired: "PAYMENT_EXPIRED",
  MerchantInactive: "MERCHANT_INACTIVE",
  // Refund (handler/http writeRefundError).
  PaymentAlreadyRefunded: "PAYMENT_ALREADY_REFUNDED",
  PaymentNotRefundable: "PAYMENT_NOT_REFUNDABLE",
  // Buat invoice (handler/http writeCreatePaymentError).
  CallbackURLRequired: "CALLBACK_URL_REQUIRED",
  // Panel admin (handler/http setAccountStatus).
  UserNotFound: "USER_NOT_FOUND",
  AdminAccountProtected: "ADMIN_ACCOUNT_PROTECTED",
  WebhookNotFound: "WEBHOOK_NOT_FOUND",
  WebhookNotRetryable: "WEBHOOK_NOT_RETRYABLE",
  // Idempotency-Key (middleware.Idempotency).
  IdempotencyInProgress: "IDEMPOTENCY_IN_PROGRESS",
  IdempotencyKeyReused: "IDEMPOTENCY_KEY_REUSED",

  // Khusus frontend, tidak pernah dikirim backend.
  // Request tidak mendapat respons HTTP sama sekali (server mati, koneksi putus).
  NetworkError: "NETWORK_ERROR",
  // Ada respons, tetapi bukan format error backend (mis. 502 dari proxy saat API mati).
  UnexpectedResponse: "UNEXPECTED_RESPONSE",
} as const;

export type ErrorCode =
  (typeof ErrorCode)[keyof typeof ErrorCode] | (string & {});

export class ApiError extends Error {
  override readonly name = "ApiError";
  /** Status HTTP; 0 berarti tidak ada respons (gagal jaringan). */
  readonly status: number;
  readonly code: ErrorCode;
  /** Detik dari header `Retry-After` (429/503), `null` bila tidak ada. */
  readonly retryAfter: number | null;

  constructor(
    status: number,
    code: ErrorCode,
    message: string,
    retryAfter: number | null = null,
  ) {
    super(message);
    this.status = status;
    this.code = code;
    this.retryAfter = retryAfter;
  }
}

/** `true` bila err adalah ApiError (dan, bila code diisi, kodenya sama). */
export function isApiError(err: unknown, code?: ErrorCode): err is ApiError {
  return err instanceof ApiError && (code === undefined || err.code === code);
}

interface ErrorBody {
  error: { code: string; message: string };
}

// Body dari server tidak bisa dipercaya bentuknya, jadi dicek satu per satu.
function isErrorBody(body: unknown): body is ErrorBody {
  if (typeof body !== "object" || body === null || !("error" in body)) {
    return false;
  }
  const { error } = body;
  return (
    typeof error === "object" &&
    error !== null &&
    "code" in error &&
    typeof error.code === "string" &&
    "message" in error &&
    typeof error.message === "string"
  );
}

function parseRetryAfter(res: Response): number | null {
  const raw = res.headers.get("Retry-After");
  if (raw === null) return null;
  const seconds = Number(raw);
  return Number.isInteger(seconds) && seconds >= 0 ? seconds : null;
}

/** Mengubah respons non-2xx menjadi ApiError, termasuk respons yang bukan JSON. */
export async function toApiError(res: Response): Promise<ApiError> {
  const body: unknown = await res.json().catch(() => null);
  const retryAfter = parseRetryAfter(res);
  if (isErrorBody(body)) {
    return new ApiError(
      res.status,
      body.error.code,
      body.error.message,
      retryAfter,
    );
  }
  return new ApiError(
    res.status,
    ErrorCode.UnexpectedResponse,
    `Server membalas HTTP ${res.status}`,
    retryAfter,
  );
}

/** Error untuk request yang tidak mendapat respons. Error asli disimpan di `cause`. */
export function networkError(cause: unknown): ApiError {
  const err = new ApiError(
    0,
    ErrorCode.NetworkError,
    "Tidak dapat terhubung ke server",
  );
  err.cause = cause;
  return err;
}
