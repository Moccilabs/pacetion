import { useEffect, useState } from "react";

export type PageSection = { id: string; title: string; danger?: boolean };

/** Links to the sections of a long page. The one that is being read is marked. */
export function OnThisPage({ sections }: { sections: PageSection[] }) {
  const [active, setActive] = useState(sections[0]?.id);
  const ids = sections.map(({ id }) => id).join(" ");

  useEffect(() => {
    const elements = ids.split(" ").flatMap((id) => document.getElementById(id) ?? []);
    const scroller = elements[0]?.closest("main");
    if (!scroller) return;
    const update = () => {
      const { top } = scroller.getBoundingClientRect();
      const atEnd = scroller.scrollTop > 0 && scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 2;
      const passed = elements.filter((element) => element.getBoundingClientRect().top - top < 120);
      setActive((atEnd ? elements.at(-1) : (passed.at(-1) ?? elements[0]))?.id);
    };
    scroller.addEventListener("scroll", update, { passive: true });
    return () => scroller.removeEventListener("scroll", update);
  }, [ids]);

  return (
    <nav aria-label="On this page" className="flex flex-col gap-2.5 xl:sticky xl:top-7">
      <p className="text-[11px] font-semibold tracking-[0.6px] text-muted-foreground uppercase">On this page</p>
      <ul className="border-l border-border">
        {sections.map(({ id, title, danger }) => (
          <li key={id}>
            <a
              href={`#${id}`}
              aria-current={active === id || undefined}
              onClick={(event) => {
                // The address stays as it is: going there would load the page again.
                event.preventDefault();
                document.getElementById(id)?.scrollIntoView();
              }}
              className={`-ml-px block border-l-2 px-3.5 py-1.5 text-[13px] ${
                active === id ? "border-foreground font-medium" : "border-transparent"
              } ${danger ? "text-destructive" : active === id ? "" : "text-muted-foreground hover:text-foreground"}`}
            >
              {title}
            </a>
          </li>
        ))}
      </ul>
    </nav>
  );
}
