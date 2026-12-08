import { AccountList } from "@/components/admin/account-list";

/** `/admin`: semua akun platform; admin bisa menonaktifkan atau mengaktifkan akun user/merchant. */
export function AdminAccountsPage() {
  return (
    <section className="flex flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h1 className="text-2xl font-semibold tracking-tight">Akun</h1>
        <p className="text-sm text-muted-foreground">
          Semua akun platform, terbaru lebih dulu. Akun admin hanya dikelola
          lewat CLI <code>cmd/admin</code>.
        </p>
      </div>
      <AccountList />
    </section>
  );
}
