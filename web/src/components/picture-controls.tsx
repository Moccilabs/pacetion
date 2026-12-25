import { ArrowUp02Icon } from "@hugeicons/core-free-icons";
import { type ChangeEvent, useRef } from "react";
import { Button } from "./button";

/** Largest picture that the server takes. It makes a small one of it. */
const maxSize = 5 << 20;

export const pictureHint = "PNG, JPEG or WebP, up to 5 MB.";

type Props = {
  /** What the picture is, for people who do not see it. */
  of: string;
  /** Smaller, with an icon and red letters, and at the left on a phone, as on the page of the workspace. */
  small?: boolean;
  hasPicture: boolean;
  pending: "upload" | "remove" | undefined;
  onUpload: (file: File) => void;
  onRemove: () => void;
  /** The browser knows already that the server would refuse the file. */
  onRefuse: (problem: string) => void;
};

/** The buttons that set and remove a picture or logo. */
export function PictureControls({ of, small = false, hasPicture, pending, onUpload, onRemove, onRefuse }: Props) {
  const input = useRef<HTMLInputElement>(null);
  const upload = useRef<HTMLButtonElement>(null);
  const choose = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = ""; // so that the same file can be chosen again
    if (!file) return;
    if (file.size > maxSize) onRefuse("This picture is larger than 5 MB.");
    else onUpload(file);
  };
  const size = small ? "small" : "default";
  return (
    <div className={`flex shrink-0 items-center gap-2 max-sm:flex-col ${small ? "max-sm:items-start" : "max-sm:items-stretch"}`}>
      <input ref={input} type="file" hidden aria-label={`File for the ${of}`} accept="image/png,image/jpeg,image/webp" onChange={choose} />
      <Button
        ref={upload}
        variant="outline"
        size={size}
        {...(small && { icon: ArrowUp02Icon })}
        aria-label={`Upload a ${of}`}
        loading={pending === "upload"}
        disabled={pending !== undefined}
        onClick={() => input.current?.click()}
      >
        Upload
      </Button>
      {hasPicture && (
        <Button
          variant={small ? "destructiveGhost" : "ghost"}
          size={size}
          aria-label={`Remove the ${of}`}
          loading={pending === "remove"}
          disabled={pending !== undefined}
          onClick={() => {
            onRemove();
            upload.current?.focus(); // this one goes away
          }}
        >
          Remove
        </Button>
      )}
    </div>
  );
}

export const PictureProblem = ({ message }: { message: string | undefined }) =>
  message ? (
    <p role="alert" className="text-[13px] break-words text-destructive">
      {message}
    </p>
  ) : null;
