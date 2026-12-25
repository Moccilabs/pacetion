import type { Status } from "../api/client";

/** Stored by name, so that they fit every theme. */
export type Color = Status["color"];

const colors: Record<Color, { name: string; dot: string; text: string; pill: string }> = {
  "chart-1": { name: "Blue", dot: "bg-chart-1", text: "text-chart-1", pill: "bg-info-muted text-info" },
  "chart-2": { name: "Orange", dot: "bg-chart-2", text: "text-chart-2", pill: "bg-warning-muted text-warning" },
  "chart-3": { name: "Green", dot: "bg-chart-3", text: "text-chart-3", pill: "bg-success-muted text-success" },
  "chart-5": { name: "Violet", dot: "bg-chart-5", text: "text-chart-5", pill: "bg-violet-muted text-violet" },
  destructive: { name: "Red", dot: "bg-destructive", text: "text-destructive", pill: "bg-destructive-muted text-destructive" },
  "muted-foreground": { name: "Grey", dot: "bg-muted-foreground", text: "text-muted-foreground", pill: "bg-muted text-muted-foreground" },
};

/** For icons that are drawn in the color. */
export const colorText = (color: Color) => colors[color].text;

/** For a word on a light background of the color. */
export const colorPill = (color: Color) => colors[color].pill;

const dotSizes = { default: "size-3", medium: "size-2.5", small: "size-1.5" };

export const ColorDot = ({ color, size = "default" }: { color: Color; size?: keyof typeof dotSizes }) => (
  <span className={`${dotSizes[size]} shrink-0 rounded-full ${colors[color].dot}`} />
);

export function ColorField({ value, onChange }: { value: Color; onChange: (color: Color) => void }) {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-[13px] font-medium">Colour</legend>
      <div className="flex flex-wrap gap-2.5">
        {(Object.keys(colors) as Color[]).map((color) => (
          <label
            key={color}
            className="relative flex size-8 cursor-pointer items-center justify-center rounded-full border border-border has-checked:border-2 has-checked:border-foreground has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ring"
          >
            <span className={`size-[18px] rounded-full ${colors[color].dot}`} />
            <input
              type="radio"
              name="color"
              aria-label={colors[color].name}
              value={color}
              checked={value === color}
              onChange={() => onChange(color)}
              className="absolute inset-0 cursor-pointer appearance-none rounded-full outline-none"
            />
          </label>
        ))}
      </div>
    </fieldset>
  );
}
