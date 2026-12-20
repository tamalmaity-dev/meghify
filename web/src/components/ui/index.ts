/**
 * Unified design-system barrel for reusable shadcn-style UI primitives.
 * Import from `@/components/ui` or individual component files.
 */
export { Badge, EmptyState, LiveIndicator, StatusBadge, type BadgeVariant } from "./badge";
export { Button, buttonVariants, type ButtonProps } from "./button";
export {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "./card";
export {
  AreaTrendChart,
  ChartCard,
  ChartEmptyState,
  ChartLegend,
  ChartTooltip,
  useChartTheme,
  type AreaSeriesConfig,
  type ChartTheme,
  type LegendItem,
} from "./chart";
export { Dropdown, type DropdownOption, type DropdownProps } from "./dropdown";
export { Input, Label, Select, Switch, Textarea } from "./input";
export { Link, type LinkProps } from "./link";
export {
  ConfirmDialog,
  DestructiveDeleteDialog,
  Modal,
  resourceCleanupOptions,
  type DestructiveOption,
  type ModalSize,
} from "./modal";
export { SectionHeading } from "./section";
export { MetricTile, ProgressBar, StatCard, usageTone } from "./stat";
export { Table, TableFooter, TableToolbar, Td, Th, Tr } from "./table";
export { Tooltip } from "./tooltip";
