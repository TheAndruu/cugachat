export const mockApp = $state({
  folders: [] as { id: number; name: string; sort_order: number }[],
  conversations: [] as { folder_id: number | null; updated_at: number }[],
  sidebarOpen: false,
});
