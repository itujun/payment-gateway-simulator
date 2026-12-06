// Halaman sementara per role sampai isinya dibuat di task masing-masing.
export function PlaceholderPage({
  title,
  task,
}: {
  title: string;
  task: string;
}) {
  return (
    <section className="flex flex-col gap-2">
      <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
      <p className="text-muted-foreground">Isi halaman ini dibuat di {task}.</p>
    </section>
  );
}
