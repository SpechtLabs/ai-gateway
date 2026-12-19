"use client";

import { LogOut, Monitor, Moon, Sun } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { type ReactNode, Suspense, useState } from "react";
import { MeProvider, useMe } from "@/components/session-context";
import { Shortcuts } from "@/components/shortcuts";
import { Empty, ErrorNote, Loading } from "@/components/states";
import { Button } from "@/components/ui/button";
import { mutate } from "@/lib/api/client";
import { type Destination, destinations, isCurrent, signedOutPath } from "@/lib/navigation";
import { applyTheme, currentTheme, type Theme, themes } from "@/lib/theme";
import { cn } from "@/lib/utils";

export function Shell({ children }: { children: ReactNode }) {
  // Loading anything on this page would sign the person in again.
  if (usePathname() === signedOutPath) return <main className="p-8">{children}</main>;

  return (
    <MeProvider>
      <a
        href="#main"
        className="sr-only z-50 rounded-md bg-ink px-3 py-1.5 text-surface focus:not-sr-only focus:absolute focus:top-2 focus:left-2"
      >
        Skip to content
      </a>
      <div className="min-h-screen md:grid md:grid-cols-[11rem_minmax(0,1fr)]">
        <Rail />
        <main id="main" tabIndex={-1} className="min-w-0 px-4 py-4 outline-none md:px-6 lg:px-8">
          <div className="mx-auto max-w-[84rem]">
            <Suspense fallback={<Loading />}>
              <Guarded>{children}</Guarded>
            </Suspense>
          </div>
        </main>
      </div>
      <Shortcuts />
    </MeProvider>
  );
}

/** Admin pages explain themselves to people who may not see them. */
function Guarded({ children }: { children: ReactNode }) {
  const path = usePathname();
  const me = useMe();
  if (me.error) return <ErrorNote error={me.error} retry={me.reload} />;
  if (!path.startsWith("/admin")) return children;
  if (!me.data) return <Loading />;
  if (me.canView) return children;
  return (
    <Empty title="This page is for viewers and admins">
      Your own usage is in{" "}
      <Link href="/" className="underline">
        Overview
      </Link>
      . An admin can give you the viewer role.
    </Empty>
  );
}

function Rail() {
  const me = useMe();
  return (
    <div className="flex items-center gap-2 bg-rail px-2 py-1.5 md:sticky md:top-0 md:h-screen md:flex-col md:items-stretch md:gap-0 md:overflow-y-auto md:px-2 md:py-4">
      <span className="px-2 font-semibold whitespace-nowrap max-sm:hidden md:mb-4">AI gateway</span>
      <nav aria-label="Main" className="flex min-w-0 overflow-x-auto md:block md:overflow-visible">
        <Destinations list={destinations.filter((destination) => !destination.admin)} />
        {me.canView && (
          <div className="flex md:mt-3 md:block md:border-t md:border-line md:pt-3">
            <Destinations list={destinations.filter((destination) => destination.admin)} />
          </div>
        )}
      </nav>
      <div className="ml-auto flex items-center md:mt-auto md:ml-0 md:block md:pt-4">
        {me.data && (
          <p className="hidden px-2 md:block">
            <span className="block truncate" title={me.data.user}>
              {me.data.name || me.data.user}
            </span>
            <span className="block truncate text-small text-ink-soft" title={me.data.groups.join(", ")}>
              {me.data.role}
            </span>
          </p>
        )}
        <div className="flex md:mt-1">
          <ThemeButton />
          <Button variant="ghost" size="icon" aria-label="Sign out" title="Sign out" onClick={signOut}>
            <LogOut aria-hidden />
          </Button>
        </div>
      </div>
    </div>
  );
}

function Destinations({ list }: { list: Destination[] }) {
  const path = usePathname();
  return list.map((destination) => {
    const current = isCurrent(destination, path);
    return (
      <Link
        key={destination.href}
        ref={current ? scrollIntoRail : undefined}
        href={destination.href}
        aria-current={current ? "page" : undefined}
        className={cn(
          "block rounded-md px-2 py-1 whitespace-nowrap text-ink-soft hover:text-ink",
          current && "bg-surface font-semibold text-ink",
        )}
      >
        {destination.label}
      </Link>
    );
  });
}

/** On a narrow screen the current page can be outside the visible part. */
function scrollIntoRail(link: HTMLElement | null) {
  link?.scrollIntoView({ block: "nearest", inline: "nearest" });
}

async function signOut() {
  try {
    await mutate("POST", "/auth/logout");
  } finally {
    window.location.assign(signedOutPath);
  }
}

const themeIcons = { system: Monitor, light: Sun, dark: Moon };

function ThemeButton() {
  // The server can't know the choice, so it is read when the button is used.
  const [theme, setTheme] = useState<Theme>();
  const Icon = themeIcons[theme ?? "system"];
  const label = theme ? `Theme: ${theme}. Change it` : "Change the theme";
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={label}
      title={label}
      onClick={() => {
        const next = themes[(themes.indexOf(currentTheme()) + 1) % themes.length];
        applyTheme(next);
        setTheme(next);
      }}
    >
      <Icon aria-hidden />
    </Button>
  );
}
