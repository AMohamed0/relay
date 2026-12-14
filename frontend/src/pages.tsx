// The pages the sidebar leads to besides the workspace. A page is listed here
// only once it works: the sidebar never links to something that is not there.
import type { ComponentType } from "react";
import type { IconName } from "./icons";
import type { State } from "./state";
import type { Dialog } from "./App";
import { Inbox, unreadCount } from "./Inbox";
import { Usage } from "./Usage";
import { Autopilot } from "./Autopilot";

export type Page = {
  id: string;
  // label is the page's name in the sidebar and the toolbar.
  label: string;
  icon: IconName;
  // badge is a count shown beside the label, such as unread items. Zero shows nothing.
  badge?: (s: State) => number;
  Component: ComponentType<{ s: State; open: (dialog: Dialog) => void }>;
};

export const pages: Page[] = [
  { id: "inbox", label: "Inbox", icon: "inbox", badge: unreadCount, Component: Inbox },
  { id: "usage", label: "Usage", icon: "usage", Component: Usage },
  { id: "autopilot", label: "Autopilot", icon: "auto", Component: Autopilot },
];
