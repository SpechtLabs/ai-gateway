"use client";

import { ChevronDown, Keyboard, LogOut, Menu, Monitor, Moon, Search, Sun, X } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { type ReactNode, Suspense, useState } from "react";
import { openPalette, Palette } from "@/components/palette";
import { MeProvider, useMe } from "@/components/session-context";
import { openShortcuts, Shortcuts } from "@/components/shortcuts";
import { Empty, ErrorNote, Loading, PageHeader } from "@/components/states";
import { Support } from "@/components/support";
import { Toaster } from "@/components/toast";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Kbd } from "@/components/ui/kbd";
import { type AccountCode, type ApiError, mutate } from "@/lib/api/client";
import { count } from "@/lib/format";
import { basePath, type Destination, destinations, groups, isCurrent, signedOutPath } from "@/lib/navigation";
import { applyTheme, currentTheme, type Theme } from "@/lib/theme";
import { cn } from "@/lib/utils";

/** The width of the band's content and of the page below it. */
const column = "mx-auto w-full max-w-[90rem] px-4 sm:px-6 lg:px-10";

export function Shell({ children }: { children: ReactNode }) {
  // Loading anything on this page would sign the person in again.
  if (usePathname() === signedOutPath) {
    return (
      <>
        <div className="bg-band text-band-foreground">
          <div className={cn(column, "flex h-14 items-center")}>
            <Wordmark />
          </div>
        </div>
        <main className={cn(column, "py-12")}>{children}</main>
      </>
    );
  }

  return (
    <MeProvider>
      <a
        href="#main"
        className="sr-only z-50 rounded-sm bg-signal px-3 py-1.5 font-semibold text-signal-foreground focus:not-sr-only focus:absolute focus:top-2 focus:left-2"
      >
        Skip to content
      </a>
      <Band />
      <KeepsContent />
      <main id="main" tabIndex={-1} className={cn(column, "flex flex-col gap-10 pt-8 pb-20 outline-none")}>
        <Suspense fallback={<Loading />}>
          <Guarded>{children}</Guarded>
        </Suspense>
      </main>
      <Shortcuts />
      <Palette />
      <Toaster />
    </MeProvider>
  );
}

/** Admin pages explain themselves to people who may not see them. */
/**
 * While the gateway keeps prompts and answers, every page says so to
 * everyone, in one quiet line: people should know before they type.
 */
function KeepsContent() {
  const kept = useMe().data?.contentStorage;
  if (!kept) return null;
  const { retentionHours: hours, readers } = kept;
  const time = hours % 24 === 0 && hours >= 48 ? `${hours / 24} days` : hours === 1 ? "an hour" : `${hours} hours`;
  return (
    <p role="note" className="border-b bg-muted py-1.5 text-sm text-muted-foreground">
      <span className={cn(column, "block text-pretty")}>
        This gateway keeps prompts and answers for {time}.{" "}
        {readers === 0
          ? "Nobody the gateway knows can read them yet."
          : readers === 1
            ? "One person can read them."
            : `${count(readers)} people can read them.`}
      </span>
    </p>
  );
}

function Guarded({ children }: { children: ReactNode }) {
  const path = usePathname();
  const me = useMe();
  if (me.error?.code) return <AccountRefused error={me.error} />;
  if (me.error) return <ErrorNote error={me.error} retry={me.reload} />;
  if (!path.startsWith("/admin")) return children;
  if (!me.data) return <Loading />;
  if (me.canView) return children;
  return (
    <Empty title="This page is for viewers and admins">
      What you spent yourself is on the <Link href="/">overview</Link>. <Support otherwise="An admin of the gateway" />{" "}
      can make you a viewer.
    </Empty>
  );
}

const refusedTitle: Record<AccountCode, string> = {
  account_deactivated: "Your account is turned off",
  account_not_provisioned: "Your account isn't set up for the gateway",
};

/**
 * The sign-in worked and the account may not use the gateway. Signing in
 * again or asking again changes nothing, so the page offers neither.
 */
function AccountRefused({ error }: { error: ApiError }) {
  return (
    <div role="alert">
      <PageHeader
        title={error.code ? refusedTitle[error.code] : error.message}
        lead={error.message}
        description={
          <>
            {error.advice.join(" ")} You are signed in, so signing in again won't change this. Reload the page once your
            account is in order.
          </>
        }
      />
    </div>
  );
}

/** The ring is the sign for a station where lines meet. */
function Wordmark() {
  return (
    <Link href="/" className="flex shrink-0 items-center gap-2.5 rounded-sm text-lg leading-none font-extrabold">
      <svg aria-hidden viewBox="0 0 20 20" className="size-5">
        <circle cx="10" cy="10" r="7" fill="none" stroke="currentColor" strokeWidth="4" />
      </svg>
      <span className="pt-0.5">AI gateway</span>
    </Link>
  );
}

const plate =
  "inline-flex h-8 items-center rounded-sm px-2.5 font-semibold whitespace-nowrap hover:bg-white/15 aria-[current=page]:bg-signal aria-[current=page]:text-signal-foreground";

function BandLink({ destination, path, className }: { destination: Destination; path: string; className?: string }) {
  const current = isCurrent(destination, path);
  return (
    <Link href={destination.href} aria-current={current ? "page" : undefined} className={cn(plate, className)}>
      <span className="pt-0.5">{destination.label}</span>
    </Link>
  );
}

/**
 * The sign above every page. Its first line holds the pages everyone has and
 * stays in view; viewers and admins get a second line that scrolls away.
 */
function Band() {
  const path = usePathname();
  const me = useMe();
  const own = destinations.filter(({ admin }) => !admin);
  const shared = groups.filter((group) => group !== "You");

  return (
    <>
      <header className="sticky top-0 z-30 bg-band text-band-foreground">
        <div className={cn(column, "flex h-14 items-center gap-4 lg:gap-8")}>
          <Wordmark />
          <nav aria-label="Main" className="flex gap-1 max-lg:hidden">
            {own.map((destination) => (
              <BandLink key={destination.href} destination={destination} path={path} />
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-1.5">
            <button
              type="button"
              aria-label="Find a page or a model"
              onClick={openPalette}
              className="flex h-8 items-center gap-2 rounded-sm border border-band-rule px-2.5 text-sm text-band-muted hover:border-band-muted hover:text-band-foreground xl:w-52"
            >
              <Search aria-hidden className="size-4" />
              <span className="pt-0.5 max-sm:hidden">Find</span>
              <Kbd className="ml-auto max-xl:hidden">Ctrl K</Kbd>
            </button>
            <Account />
            <Directory />
          </div>
        </div>
      </header>
      {me.canView && (
        <nav aria-label="Organization and platform" className="bg-band text-band-foreground max-lg:hidden">
          <div className={cn(column, "flex h-11 items-center gap-8 border-t border-band-rule text-sm")}>
            {shared.map((group) => (
              <div key={group} className="flex items-center gap-1">
                <span className="mr-2 pt-0.5 text-band-muted">{group}</span>
                {destinations
                  .filter((destination) => destination.group === group)
                  .map((destination) => (
                    <BandLink key={destination.href} destination={destination} path={path} className="h-7" />
                  ))}
              </div>
            ))}
          </div>
        </nav>
      )}
    </>
  );
}

/** On a small screen the whole band folds into one list. */
function Directory() {
  const path = usePathname();
  const me = useMe();
  const [open, setOpen] = useState(false);
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="flex h-8 items-center gap-2 rounded-sm bg-band-foreground px-2.5 text-sm font-semibold text-band lg:hidden"
      >
        <Menu aria-hidden className="size-4" />
        <span className="pt-0.5">Menu</span>
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          showCloseButton={false}
          className="top-0 left-0 block h-svh max-w-none translate-x-0 translate-y-0 overflow-y-auto rounded-none border-0 bg-band p-0 text-band-foreground sm:max-w-none"
        >
          <div className={cn(column, "flex h-14 items-center justify-between")}>
            <DialogTitle className="text-lg font-extrabold">Where to</DialogTitle>
            <DialogDescription className="sr-only">Every page you can open.</DialogDescription>
            <DialogClose className="flex h-8 items-center gap-2 rounded-sm bg-band-foreground px-2.5 text-sm font-semibold text-band">
              <X aria-hidden className="size-4" />
              <span className="pt-0.5">Close</span>
            </DialogClose>
          </div>
          <nav aria-label="All pages" className={cn(column, "pb-10")}>
            {groups.map((group) => {
              const list = destinations.filter((destination) => destination.group === group);
              if (list.some(({ admin }) => admin) && !me.canView) return null;
              return (
                <div key={group} className="border-t border-band-rule py-4">
                  <p className="mb-1 text-sm text-band-muted">{group}</p>
                  <ul>
                    {list.map((destination) => {
                      const current = isCurrent(destination, path);
                      return (
                        <li key={destination.href}>
                          <Link
                            href={destination.href}
                            aria-current={current ? "page" : undefined}
                            onClick={() => setOpen(false)}
                            className="-mx-2 flex items-baseline gap-3 rounded-sm px-2 py-1.5 aria-[current=page]:bg-signal aria-[current=page]:text-signal-foreground"
                          >
                            <span className="text-2xl leading-tight font-extrabold">{destination.label}</span>
                            <span className={cn("truncate text-sm", !current && "text-band-muted")}>
                              {destination.about}
                            </span>
                          </Link>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              );
            })}
          </nav>
        </DialogContent>
      </Dialog>
    </>
  );
}

const themeChoices: { value: Theme; label: string; icon: typeof Sun }[] = [
  { value: "system", label: "Like the system", icon: Monitor },
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
];

const roles = {
  user: "You see your own spending.",
  viewer: "You see everyone's spending.",
  admin: "You see everyone's spending and can change budgets and access.",
};

function Account() {
  const me = useMe();
  // The server can't know the choice, so it is read when the menu opens.
  const [theme, setTheme] = useState<Theme>("system");
  const name = me.data?.name || me.data?.user || "Signed in";

  return (
    <DropdownMenu onOpenChange={(open) => open && setTheme(currentTheme())}>
      <DropdownMenuTrigger
        aria-label={`Account of ${name}`}
        className="flex h-8 max-w-48 items-center gap-1.5 rounded-sm px-2 text-sm font-semibold hover:bg-white/15 aria-expanded:bg-white/15"
      >
        <span className="truncate pt-0.5 max-sm:sr-only">{name}</span>
        <span aria-hidden className="pt-0.5 sm:hidden">
          You
        </span>
        <ChevronDown aria-hidden className="size-4 shrink-0" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-72">
        {me.data && (
          <>
            <div className="px-2 py-1.5">
              <p className="font-bold">{name}</p>
              <p className="text-sm text-muted-foreground">{roles[me.data.role]}</p>
              {me.data.groups.length > 0 && (
                <p className="mt-1 text-sm text-muted-foreground">
                  Your groups: <span className="text-popover-foreground">{me.data.groups.join(", ")}</span>
                </p>
              )}
            </div>
            <DropdownMenuSeparator />
          </>
        )}
        <DropdownMenuGroup>
          <DropdownMenuLabel>Colors</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={theme}
            onValueChange={(next: Theme) => {
              applyTheme(next);
              setTheme(next);
            }}
          >
            {themeChoices.map(({ value, label, icon: Icon }) => (
              <DropdownMenuRadioItem key={value} value={value}>
                <Icon aria-hidden />
                {label}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onClick={openShortcuts}>
          <Keyboard aria-hidden />
          Keys and filters
          <Kbd className="ml-auto">?</Kbd>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={signOut}>
          <LogOut aria-hidden />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

async function signOut() {
  try {
    await mutate("POST", "/auth/logout");
  } finally {
    window.location.assign(basePath + signedOutPath);
  }
}
