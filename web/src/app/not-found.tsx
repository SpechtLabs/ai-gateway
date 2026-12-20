import Link from "next/link";
import { PageHeader } from "@/components/states";
import { destinations } from "@/lib/navigation";

export default function NotFound() {
  return (
    <>
      <PageHeader
        title="There is no page at this address"
        description="The link may be old, or a letter went missing on the way. These pages exist:"
      />
      <ul className="-mt-4 space-y-1">
        {destinations
          .filter(({ admin }) => !admin)
          .map(({ href, label, about }) => (
            <li key={href}>
              <Link href={href} className="link font-bold">
                {label}
              </Link>
              <span className="text-muted-foreground">, {about.charAt(0).toLowerCase() + about.slice(1)}</span>
            </li>
          ))}
      </ul>
    </>
  );
}
