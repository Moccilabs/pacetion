import { BulbIcon } from "@hugeicons/core-free-icons";
import { type Block, isLink, type Inline, type StyledText } from "@pacetion/editor-schema";
import { Fragment, type ReactNode } from "react";
import { Checkbox } from "../../components/field";
import { Icon } from "../../components/icon";
import { embedOf, EmbedNames, embedsIn, EmbedView, type TextPlace } from "../../editor/embeds";

/**
 * A formatted text for reading. It is made of the blocks that this version knows, never of HTML,
 * and needs nothing of the editor.
 */
export const ReadableText = ({ place, blocks }: { place: TextPlace; blocks: Block[] }) => (
  <EmbedNames place={place} embeds={embedsIn(blocks)}>
    <Blocks blocks={blocks} />
  </EmbedNames>
);

function Blocks({ blocks }: { blocks: Block[] }) {
  return runs(blocks).map((run) => <Run key={run[0]!.id} blocks={run} />);
}

/** Puts the neighbors together that are one list. */
function runs(blocks: Block[]): Block[][] {
  const found: Block[][] = [];
  for (const block of blocks) {
    const last = found.at(-1);
    if (last && last[0]!.type === block.type && isListItem(block)) last.push(block);
    else found.push([block]);
  }
  return found;
}

const isListItem = ({ type }: Block) => type === "bulletListItem" || type === "numberedListItem" || type === "checkListItem";

const inlineOf = ({ content }: Block): Inline[] => (Array.isArray(content) ? content : []);

const list = "flex flex-col gap-2.5 leading-[21px] text-muted-foreground";
const inside = "mt-2.5 flex flex-col gap-2.5 text-foreground";
/** The dots change with the depth, as in the editor. */
const dots = "list-disc [ul_&]:list-[circle] [ul_ul_&]:list-[square]";

function Run({ blocks }: { blocks: Block[] }): ReactNode {
  const block = blocks[0]!;
  const children = block.children.length > 0 && (
    <div className="flex flex-col gap-2.5 pl-6">
      <Blocks blocks={block.children} />
    </div>
  );
  switch (block.type) {
    case "bulletListItem":
      return <ul className={`${list} ${dots} pl-4`}>{blocks.map(listItem)}</ul>;
    case "numberedListItem":
      return (
        <ol start={block.props.start ?? 1} className={`${list} list-decimal pl-6`}>
          {blocks.map(listItem)}
        </ol>
      );
    case "checkListItem":
      return (
        <ul className={list}>
          {blocks.map((item) => (
            <li key={item.id}>
              <Checkbox
                label={<Text content={inlineOf(item)} />}
                checked={item.type === "checkListItem" && item.props.checked}
                disabled
                className="flex! items-start! text-[14px]! *:first:mt-[2.5px] [&_input]:opacity-100!"
              />
              {item.children.length > 0 && (
                <div className={`${inside} pl-6`}>
                  <Blocks blocks={item.children} />
                </div>
              )}
            </li>
          ))}
        </ul>
      );
    case "heading": {
      // The title of the page and the names of its parts come before them.
      const Heading = (["h3", "h4", "h5"] as const)[block.props.level - 1]!;
      return (
        <>
          <Heading className={`font-semibold not-first:mt-2 ${["text-[20px] leading-7 tracking-[-0.3px]", "text-[17px] leading-6 tracking-[-0.2px]", "text-[15px]"][block.props.level - 1]}`}>
            <Text content={block.content} />
          </Heading>
          {children}
        </>
      );
    }
    case "quote":
      return (
        <>
          <blockquote className="border-l-2 border-border pl-3.5 text-muted-foreground">
            <Text content={block.content} />
          </blockquote>
          {children}
        </>
      );
    case "codeBlock": {
      const code = block.content.map(({ text }) => text).join("");
      return (
        <>
          <pre className="overflow-x-auto rounded-lg border border-border bg-muted px-3.5 py-3 font-mono text-[13px] leading-5">
            <code>
              {code}
              {/* A browser leaves out the last line when it is empty. */}
              {(code === "" || code.endsWith("\n")) && "\n"}
            </code>
          </pre>
          {children}
        </>
      );
    }
    case "table": {
      const { headerRows, headerCols, rows } = block.content;
      return (
        <>
          <div className="overflow-x-auto">
            <table className="border-collapse text-left">
              <tbody>
                {rows.map(({ cells }, row) => (
                  <tr key={row}>
                    {cells.map(({ content, props: { colspan, rowspan } }, column) => {
                      const isHeader = (headerRows && row === 0) || (headerCols && column === 0);
                      const Cell = isHeader ? "th" : "td";
                      return (
                        <Cell key={column} colSpan={colspan} rowSpan={rowspan} className={`h-9 min-w-30 border border-border px-2.5 py-1.5 align-top ${isHeader ? "bg-muted font-semibold" : ""}`}>
                          <Text content={content} />
                        </Cell>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {children}
        </>
      );
    }
    case "callout":
      return (
        <>
          <div className="flex gap-3 rounded-lg border border-warning-border bg-warning-muted px-4 py-3.5 text-[14px] leading-[22px]">
            <Icon icon={BulbIcon} size={18} className="mt-0.5 text-warning" />
            <p className="min-w-0 flex-1 text-muted-foreground [&_strong]:text-foreground">
              <Text content={block.content} />
            </p>
          </div>
          {children}
        </>
      );
    case "image":
      return (
        <>
          <div>
            <EmbedView embed={{ type: "image", ...block.props }} />
          </div>
          {children}
        </>
      );
    case "paragraph":
      return (
        <>
          <p className="min-h-[22px]">
            <Text content={block.content} isParagraph />
          </p>
          {children}
        </>
      );
    default:
      return null; // a newer version wrote it
  }
}

const listItem = (item: Block) => (
  <li key={item.id}>
    <Text content={inlineOf(item)} />
    {item.children.length > 0 && (
      <div className={`${inside} ${item.type === "bulletListItem" ? "ml-2" : ""}`}>
        <Blocks blocks={item.children} />
      </div>
    )}
  </li>
);

/** Parts of a text have nothing but their place. */
const Text = ({ content, isParagraph = false }: { content: Inline[]; isParagraph?: boolean }) => (
  // An empty line keeps its height, as in the editor.
  <span className="whitespace-pre-wrap empty:before:content-['\200b']">
    {content.map((part, n) => {
      if (part.type === "text") return <Fragment key={n}>{styled(part)}</Fragment>;
      if (part.type !== "link") return <EmbedView key={n} embed={embedOf(part)} isAlone={isParagraph && content.length === 1} />;
      const texts = part.content.map((text, m) => <Fragment key={m}>{styled(text)}</Fragment>);
      return isLink(part.href) ? (
        <a key={n} href={part.href} target="_blank" rel="noopener noreferrer nofollow" className="rounded-[2px] text-info underline underline-offset-2">
          {texts}
        </a>
      ) : (
        <Fragment key={n}>{texts}</Fragment>
      );
    })}
  </span>
);

function styled({ text, styles }: StyledText): ReactNode {
  let node: ReactNode = text;
  if (styles.code) node = <code className="rounded-[4px] bg-muted px-1 py-0.5 font-mono text-[13px]">{node}</code>;
  if (styles.bold) node = <strong className="font-semibold">{node}</strong>;
  if (styles.italic) node = <em>{node}</em>;
  if (styles.underline) node = <u>{node}</u>;
  if (styles.strike) node = <s>{node}</s>;
  return node;
}
