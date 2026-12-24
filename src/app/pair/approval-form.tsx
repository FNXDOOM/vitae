"use client";

import { useState, type FormEvent } from "react";

import { Button } from "@/components/ui/button";
import { controlClassName } from "@/components/ui/field";

export function ApprovalForm({ id }: { id: string }) {
  const [pending, setPending] = useState(false);
  const [approved, setApproved] = useState(false);
  const [error, setError] = useState("");

  async function approve(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const code = new FormData(event.currentTarget).get("code");
    setError("");
    setPending(true);
    try {
      const result = await fetch(`/api/mobile/v1/pairings/${id}/approve`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code }), redirect: "error",
      });
      if (result.status === 204) setApproved(true);
      else if (result.status === 401) setError("Your session ended. Reload to sign in.");
      else if (result.status === 429) setError("Too many attempts. Wait a minute before trying again.");
      else if (result.status === 403) setError("Check the code on your phone and try again.");
      else if (result.status >= 500) setError("Vitae could not reach the mobile service. Try again.");
      else setError("This pairing is unavailable. Start a new one on your phone.");
    } catch {
      setError("Could not reach Vitae. Check your connection and try again.");
    } finally {
      setPending(false);
    }
  }

  if (approved) return <p role="status">Approved. Return to Vitae on your phone to finish connecting.</p>;
  return (
    <form onSubmit={approve} className="flex flex-col gap-5">
      <p className="text-sm leading-relaxed text-muted">
        Only approve a request you started on your own phone. This grants a personal token with read and write access across your profiles. Revoke it in Settings.
      </p>
      <label className="flex flex-col gap-2 text-sm">
        Six-digit code shown on your phone
        <input name="code" inputMode="numeric" autoComplete="off" required pattern="[0-9]{6}" maxLength={6} className={controlClassName} />
      </label>
      {error && <p role="alert" className="text-sm">{error}</p>}
      <Button type="submit" disabled={pending}>{pending ? "Approving…" : "Approve phone"}</Button>
    </form>
  );
}
