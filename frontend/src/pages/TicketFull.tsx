import { ArrowLeft } from "lucide-react";
import { Link, useParams } from "react-router-dom";
import { TicketPanel } from "@/components/TicketPanel";
export default function TicketFull() {
  const { number } = useParams();
  return (
    <div className="mx-auto max-w-5xl">
      <Link to="/tickets" className="mx-6 my-4 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />All tickets</Link>
      <TicketPanel key={number} number={number!} full />
    </div>
  );
}
