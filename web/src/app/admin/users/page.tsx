import type { Metadata } from "next";
import { UsersView } from "@/views/users";

export const metadata: Metadata = { title: "Users" };

export default function Page() {
  return <UsersView />;
}
