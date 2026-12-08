import { useSearchParams } from "react-router";

/**
 * Filter daftar disimpan di query string URL: tautan bisa dibagikan, filter bertahan saat reload,
 * dan tombol back bekerja. `update` mengganti entri history (tidak menumpuk satu entri per klik)
 * dan menghapus nilai kosong. Mengganti filter berarti daftar dimuat dari halaman pertama lagi,
 * karena cursor lama milik filter lama.
 */
export function useUrlFilters<K extends string>() {
  const [params, setParams] = useSearchParams();

  function update(patch: Partial<Record<K, string>>) {
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const key in patch) {
          const value = patch[key];
          if (value === undefined || value === "") next.delete(key);
          else next.set(key, value);
        }
        return next;
      },
      { replace: true },
    );
  }

  return { get: (key: K) => params.get(key) ?? "", update };
}
