import type { Metadata } from "next";
import { UserView } from "@/views/user";

export const metadata: Metadata = { title: "User" };

export default function Page() {
  return <UserView />;
}
