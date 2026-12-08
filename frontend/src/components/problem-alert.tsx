import { CircleAlertIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";

/**
 * Halaman tidak bisa menampilkan datanya (tautan rusak, data tidak ada) + satu jalan keluar.
 * Bukan untuk error yang bisa dicoba lagi; itu `QueryError`.
 */
export function ProblemAlert({
  title,
  children,
  action,
}: {
  title: string;
  children: ReactNode;
  action: { to: string; label: string };
}) {
  return (
    <Alert>
      <CircleAlertIcon aria-hidden />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <p>{children}</p>
        <Button asChild variant="outline" size="sm" className="mt-2">
          <Link to={action.to}>{action.label}</Link>
        </Button>
      </AlertDescription>
    </Alert>
  );
}
