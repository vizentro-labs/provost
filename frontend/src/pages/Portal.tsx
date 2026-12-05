import { Assistant } from "@/components/Assistant";

// A plain conversation. Everything else (the item list, your requests) is one click away in the menu.
export default function Portal() {
  return <div className="h-[calc(100dvh-9.5rem)]"><Assistant /></div>;
}
