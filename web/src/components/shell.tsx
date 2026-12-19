"use client";

import { ChevronsUpDown, Keyboard, LogOut, Monitor, Moon, Search, Sun, Waypoints } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { Fragment, type ReactNode, Suspense, useState } from "react";
import { openPalette, Palette } from "@/components/palette";
import { MeProvider, useMe } from "@/components/session-context";
import { openShortcuts, Shortcuts } from "@/components/shortcuts";
import { Empty, ErrorNote, Loading } from "@/components/states";
import { Toaster } from "@/components/toast";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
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
import { Separator } from "@/components/ui/separator";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
} from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";
import { mutate } from "@/lib/api/client";
import { basePath, destinations, groups, isCurrent, signedOutPath } from "@/lib/navigation";
import { applyTheme, currentTheme, type Theme } from "@/lib/theme";

export function Shell({ children }: { children: ReactNode }) {
  // Loading anything on this page would sign the person in again.
  if (usePathname() === signedOutPath) return <main className="p-8">{children}</main>;

  return (
    <MeProvider>
      <TooltipProvider>
        <a
          href="#main"
          className="sr-only z-50 rounded-md bg-primary px-3 py-1.5 text-primary-foreground focus:not-sr-only focus:absolute focus:top-2 focus:left-2"
        >
          Skip to content
        </a>
        <SidebarProvider>
          <Navigation />
          <SidebarInset className="min-w-0 bg-page">
            <TopBar />
            <main id="main" tabIndex={-1} className="min-w-0 flex-1 px-4 py-6 outline-none md:px-6 lg:px-8">
              <div className="mx-auto flex max-w-[88rem] flex-col gap-6">
                <Suspense fallback={<Loading />}>
                  <Guarded>{children}</Guarded>
                </Suspense>
              </div>
            </main>
          </SidebarInset>
        </SidebarProvider>
        <Shortcuts />
        <Palette />
        <Toaster />
      </TooltipProvider>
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
      Your own usage is in <Link href="/">Overview</Link>. An admin can give you the viewer role.
    </Empty>
  );
}

function Navigation() {
  const path = usePathname();
  const me = useMe();
  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link href="/" />}>
              <span className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-sidebar-primary-foreground">
                <Waypoints aria-hidden className="size-4" />
              </span>
              <span className="grid flex-1 text-left leading-tight">
                <span className="truncate font-display text-base font-semibold">AI gateway</span>
                <span className="truncate text-xs text-sidebar-foreground/60">Models, usage and budgets</span>
              </span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <nav aria-label="Main">
          {groups.map((group) => {
            const list = destinations.filter((destination) => destination.group === group);
            if (list.some(({ admin }) => admin) && !me.canView) return null;
            return (
              <SidebarGroup key={group}>
                <SidebarGroupLabel>{group}</SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarMenu>
                    {list.map((destination) => {
                      const current = isCurrent(destination, path);
                      return (
                        <SidebarMenuItem key={destination.href}>
                          <SidebarMenuButton
                            isActive={current}
                            tooltip={destination.label}
                            render={<Link href={destination.href} aria-current={current ? "page" : undefined} />}
                          >
                            <destination.icon aria-hidden />
                            <span>{destination.label}</span>
                          </SidebarMenuButton>
                        </SidebarMenuItem>
                      );
                    })}
                  </SidebarMenu>
                </SidebarGroupContent>
              </SidebarGroup>
            );
          })}
        </nav>
      </SidebarContent>
      <SidebarFooter>
        <Account />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}

function initials(name: string): string {
  const words = name.split(/[\s@._:-]+/).filter(Boolean);
  return ((words[0]?.[0] ?? "?") + (words[1]?.[0] ?? "")).toUpperCase();
}

const themeChoices: { value: Theme; label: string; icon: typeof Sun }[] = [
  { value: "system", label: "System", icon: Monitor },
  { value: "light", label: "Light", icon: Sun },
  { value: "dark", label: "Dark", icon: Moon },
];

function Account() {
  const me = useMe();
  // The server can't know the choice, so it is read when the menu opens.
  const [theme, setTheme] = useState<Theme>("system");
  const name = me.data?.name || me.data?.user || "Signed in";

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu onOpenChange={(open) => open && setTheme(currentTheme())}>
          <DropdownMenuTrigger render={<SidebarMenuButton size="lg" aria-label={`Account of ${name}`} />}>
            <Avatar className="size-8 rounded-lg">
              <AvatarFallback className="rounded-lg bg-sidebar-accent text-sidebar-accent-foreground">
                {initials(name)}
              </AvatarFallback>
            </Avatar>
            <span className="grid flex-1 text-left leading-tight">
              <span className="truncate font-medium" title={me.data?.user}>
                {name}
              </span>
              <span className="truncate text-xs text-sidebar-foreground/60" title={me.data?.groups.join(", ")}>
                {me.data?.role ?? "Loading"}
              </span>
            </span>
            <ChevronsUpDown aria-hidden className="ml-auto size-4" />
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="start" className="min-w-56">
            <DropdownMenuGroup>
              <DropdownMenuLabel>Theme</DropdownMenuLabel>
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
      </SidebarMenuItem>
    </SidebarMenu>
  );
}

function TopBar() {
  const path = usePathname();
  const current = destinations.find((destination) => isCurrent(destination, path));
  const detail = current && path !== current.href && path !== `${current.href}/`;

  return (
    <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center gap-2 border-b bg-background/85 px-4 backdrop-blur">
      <SidebarTrigger className="-ml-1" />
      <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
      <Breadcrumb className="min-w-0">
        <BreadcrumbList className="flex-nowrap">
          {current && (
            <Fragment>
              <BreadcrumbItem className="max-sm:hidden">{current.group}</BreadcrumbItem>
              <BreadcrumbSeparator className="max-sm:hidden" />
              <BreadcrumbItem>
                {detail ? (
                  <BreadcrumbLink render={<Link href={current.href} />}>{current.label}</BreadcrumbLink>
                ) : (
                  <BreadcrumbPage>{current.label}</BreadcrumbPage>
                )}
              </BreadcrumbItem>
              {detail && (
                <Fragment>
                  <BreadcrumbSeparator />
                  <BreadcrumbItem>
                    <BreadcrumbPage>Details</BreadcrumbPage>
                  </BreadcrumbItem>
                </Fragment>
              )}
            </Fragment>
          )}
        </BreadcrumbList>
      </Breadcrumb>
      <div className="ml-auto flex items-center gap-1">
        <Button
          variant="outline"
          size="sm"
          className="text-muted-foreground sm:w-56 sm:justify-start"
          aria-label="Jump to a page or a model"
          onClick={openPalette}
        >
          <Search aria-hidden />
          <span className="max-sm:hidden">Jump to…</span>
          <Kbd className="ml-auto max-sm:hidden">Ctrl K</Kbd>
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Keys and filters"
          title="Keys and filters"
          onClick={openShortcuts}
        >
          <Keyboard aria-hidden />
        </Button>
      </div>
    </header>
  );
}

async function signOut() {
  try {
    await mutate("POST", "/auth/logout");
  } finally {
    window.location.assign(basePath + signedOutPath);
  }
}
