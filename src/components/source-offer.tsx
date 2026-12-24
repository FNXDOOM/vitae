export function SourceOffer() {
  return (
    <p className="text-sm leading-relaxed text-muted">
      <a href="/vitae-source.zip" download className="font-medium text-ink underline underline-offset-2">
        Download source (ZIP)
      </a>{" "}
      · Based on Dossier ·{" "}
      <a href="/vitae-license.txt" className="underline underline-offset-2">AGPL-3.0</a>
      {" "}· No warranty
    </p>
  );
}
