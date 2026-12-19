import Link from "next/link";
import { Empty } from "@/components/states";

export default function NotFound() {
  return (
    <Empty title="There is no page at this address">
      Check the link, or start from the{" "}
      <Link href="/" className="underline">
        overview
      </Link>
      .
    </Empty>
  );
}
