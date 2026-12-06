import { describe, expect, it, vi } from "vitest";

import { ApiError, ErrorCode } from "@/lib/api-error";
import {
  getFreshAccessToken,
  getSession,
  refreshSession,
  startSession,
  subscribeSession,
  clearSession,
} from "@/lib/session";
import { apiErr, gate, json, setupFakeApi, tokenBody } from "@/test/fake-api";

const api = setupFakeApi();
const REFRESH = "/api/v1/auth/refresh";

describe("penyimpanan sesi", () => {
  it("expiresAt dihitung dari expires_in dan jam browser", () => {
    const session = startSession(tokenBody("a", 900), 1_000_000);

    expect(session.expiresAt).toBe(1_000_000 + 900_000);
    expect(getSession()).toEqual(session);
  });

  it("pelanggan diberi tahu saat sesi berubah, dan berhenti setelah unsubscribe", () => {
    const listener = vi.fn();
    const unsubscribe = subscribeSession(listener);

    startSession(tokenBody("a"));
    clearSession();
    clearSession(); // sudah kosong: tidak ada perubahan, tidak ada pemberitahuan
    unsubscribe();
    startSession(tokenBody("b"));

    expect(listener).toHaveBeenCalledTimes(2);
  });
});

describe("refreshSession", () => {
  it("menyimpan sesi dari body refresh dan mengirim cookie (credentials same-origin)", async () => {
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    const session = await refreshSession();

    expect(session.accessToken).toBe("baru");
    expect(getSession()?.user.role).toBe("user");
    const [call] = api.callsTo(REFRESH);
    expect(call?.method).toBe("POST");
    expect(call?.credentials).toBe("same-origin");
  });

  it("pemanggil bersamaan berbagi satu request (single-flight)", async () => {
    const hold = gate();
    api.routes[REFRESH] = async () => {
      await hold.opened;
      return json(200, tokenBody("baru"));
    };

    const all = Promise.all(Array.from({ length: 5 }, () => refreshSession()));
    hold.release();
    const sessions = await all;

    expect(api.callsTo(REFRESH)).toHaveLength(1);
    expect(new Set(sessions).size).toBe(1);
  });

  it("selesai satu putaran, refresh berikutnya mengirim request baru", async () => {
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await refreshSession();
    await refreshSession();

    expect(api.callsTo(REFRESH)).toHaveLength(2);
  });

  it("menunggu Web Lock yang dipegang tab lain sebelum mengirim", async () => {
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));
    const otherTab = gate();
    const lockHeld = gate();
    const otherTabDone = navigator.locks.request(
      "paywaysim:refresh",
      async () => {
        lockHeld.release();
        await otherTab.opened;
      },
    );
    await lockHeld.opened;

    const pending = refreshSession();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(api.callsTo(REFRESH)).toHaveLength(0);

    otherTab.release();
    await otherTabDone;
    await pending;
    expect(api.callsTo(REFRESH)).toHaveLength(1);
  });

  it.each([
    [401, ErrorCode.InvalidRefreshToken],
    [403, ErrorCode.AccountDisabled],
  ])("gagal %i (%s): sesi dihapus", async (status, code) => {
    startSession(tokenBody("lama"));
    api.routes[REFRESH] = () => apiErr(status, code);

    await expect(refreshSession()).rejects.toMatchObject({ status, code });
    expect(getSession()).toBeNull();
  });

  it("gagal sementara (500, jaringan putus): sesi dibiarkan", async () => {
    startSession(tokenBody("lama"));

    api.routes[REFRESH] = () => apiErr(500, ErrorCode.InternalError);
    await expect(refreshSession()).rejects.toMatchObject({ status: 500 });
    expect(getSession()?.accessToken).toBe("lama");

    api.routes[REFRESH] = () => {
      throw new TypeError("fetch failed");
    };
    await expect(refreshSession()).rejects.toMatchObject({
      status: 0,
      code: ErrorCode.NetworkError,
    });
    expect(getSession()?.accessToken).toBe("lama");
  });
});

describe("getFreshAccessToken", () => {
  const now = 1_000_000;

  it("tanpa sesi: null tanpa request", async () => {
    await expect(getFreshAccessToken(now)).resolves.toBeNull();
    expect(api.calls).toHaveLength(0);
  });

  it("masih lama sebelum kedaluwarsa: token sekarang tanpa refresh", async () => {
    startSession(tokenBody("lama", 900), now);

    await expect(getFreshAccessToken(now + 60_000)).resolves.toBe("lama");
    expect(api.calls).toHaveLength(0);
  });

  it("kurang dari 30 detik lagi: refresh dulu", async () => {
    startSession(tokenBody("lama", 900), now);
    api.routes[REFRESH] = () => json(200, tokenBody("baru"));

    await expect(getFreshAccessToken(now + 880_000)).resolves.toBe("baru");
    expect(api.callsTo(REFRESH)).toHaveLength(1);
  });

  it("refresh gagal sementara tetapi token belum habis: token lama dipakai", async () => {
    startSession(tokenBody("lama", 900), now);
    api.routes[REFRESH] = () => apiErr(503, ErrorCode.ServiceUnavailable);

    await expect(getFreshAccessToken(now + 880_000)).resolves.toBe("lama");
  });

  it("refresh gagal sementara dan token sudah habis: error dilempar", async () => {
    startSession(tokenBody("lama", 900), now);
    api.routes[REFRESH] = () => apiErr(503, ErrorCode.ServiceUnavailable);

    await expect(getFreshAccessToken(now + 900_000)).rejects.toBeInstanceOf(
      ApiError,
    );
  });

  it("refresh ditolak 401 walau token belum habis: error dilempar, sesi hilang", async () => {
    startSession(tokenBody("lama", 900), now);
    api.routes[REFRESH] = () => apiErr(401, ErrorCode.InvalidRefreshToken);

    await expect(getFreshAccessToken(now + 880_000)).rejects.toMatchObject({
      status: 401,
    });
    expect(getSession()).toBeNull();
  });
});
