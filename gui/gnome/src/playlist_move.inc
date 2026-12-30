/* One preview belongs to one opening of the playlist, not just its ID. */

typedef struct {
  AdwDialog *dialog;
  AdwNavigationPage *page; /* our ref: it can be closed while the dialog is open */
  ListPage *list;          /* on it */
  GtkListView *positions;
  GtkSingleSelection *choice; /* of it */
  GtkSpinButton *place;       /* the same choice as a number, for a place far away */
  GPtrArray *shown;           /* the GtkListItems that have a row now */
  GtkWidget *save;
  GCancellable *approval;
  GPtrArray *rows; /* original DzTrack objects, never the playing queue */
  char *listener, *id;
  guint from, to;
  gboolean saving;
} SongMove;

/* Only owned strings cross to the worker. */
typedef struct {
  char *listener, *id, *request, *reply, *browse;
} MoveJob;

static void move_job_free(gpointer data) {
  MoveJob *j = data;
  g_free(j->listener);
  g_free(j->id);
  g_free(j->request);
  g_free(j->reply);
  g_free(j->browse);
  g_free(j);
}

static void move_free(gpointer data) {
  SongMove *m = data;
  g_ptr_array_unref(m->rows);
  g_ptr_array_unref(m->shown);
  g_object_unref(m->approval);
  g_clear_object(&m->page);
  g_free(m->listener);
  g_free(m->id);
  g_free(m);
}

static void move_closed(AdwDialog *dialog, App *a) {
  SongMove *m = g_object_get_data(G_OBJECT(dialog), "song-move");
  g_cancellable_cancel(m->approval);
  if (a->order_dialog == dialog) a->order_dialog = NULL;
}

static void move_dismiss(App *a) {
  AdwDialog *dialog = a->order_dialog;
  if (!dialog) return;
  move_closed(dialog, a);
  dialog_dismiss(dialog);
}

static void order_retire(App *a, ListPage *l) {
  l->order_ready = FALSE;
  l->order_revision++;
  SongMove *m = a->order_dialog ? g_object_get_data(G_OBJECT(a->order_dialog), "song-move") : NULL;
  if (m && m->list == l) move_dismiss(a);
}
/* A change of the login, even one that fails: no list may be edited until it is loaded again. */
static void orders_retire(App *a) {
  for (AdwNavigationPage *p = adw_navigation_view_get_visible_page(a->nav); p;
       p = adw_navigation_view_get_previous_page(a->nav, p))
    if (list_of(p)) order_retire(a, list_of(p));
}
/* What a menu that is open was made for. Both numbers only go up. */
static gpointer order_stamp(App *a, ListPage *l) {
  return GUINT_TO_POINTER(a->order_revision + l->order_revision);
}

static void order_rows_changed(GListModel *store, guint at, guint removed, guint added, gpointer data) {
  (void)store; (void)at; (void)removed; (void)added;
  order_retire(APP, data);
}

/* The list on screen if its songs can be moved, or NULL. Check the count on the
 * editable library row as well. A browse fetch can return only its early pages.
 * The editor checks the current count again. */
static ListPage *order_list(App *a) {
  ListPage *l = visible_list(a);
  if (!l || !l->order_ready || !can_write_library(a) || !can_remove_from_playlist(a)) return NULL;
  guint n = g_list_model_get_n_items(G_LIST_MODEL(l->rows));
  if (n < 2) return NULL;
  GtkWidget *row = sidebar_editable_row(a, l->id);
  return row && GPOINTER_TO_UINT(g_object_get_data(G_OBJECT(row), "order-count")) == n ? l : NULL;
}

static gboolean move_current(SongMove *m) {
  if (APP->order_dialog != m->dialog || order_list(APP) != m->list ||
      g_strcmp0(m->listener, APP->listener_key) || g_strcmp0(m->id, m->list->id) ||
      g_cancellable_is_cancelled(m->approval)) return FALSE;
  for (guint i = 0; i < m->rows->len; i++) {
    g_autoptr(DzTrack) row = g_list_model_get_item(G_LIST_MODEL(m->list->rows), i);
    if (row != g_ptr_array_index(m->rows, i)) return FALSE;
  }
  return TRUE;
}

static gboolean order_valid_id(const char *id) {
  if (!id || !*id || *id == '0') return FALSE;
  for (const char *p = id; *p; p++)
    if (!g_ascii_isdigit(*p)) return FALSE;
  errno = 0;
  g_ascii_strtoull(id, NULL, 10);
  return errno == 0;
}

/* Source positions for the numbered preview and the verified server reply.
 * Both endpoints are final zero-based positions, even at the last song. */
static DzTrack *move_song(SongMove *m, guint i) {
  if (i == m->to) i = m->from;
  else if (m->from < m->to && i >= m->from && i < m->to) i++;
  else if (m->to < m->from && i > m->to && i <= m->from) i--;
  return g_ptr_array_index(m->rows, i);
}

/* What one row of the preview says. Only the rows near the visible ones exist. */
static void move_row_show(SongMove *m, GtkListItem *item) {
  guint i = gtk_list_item_get_position(item);
  if (i >= m->rows->len) return;
  DzTrack *song = move_song(m, i);
  GtkWidget *row = gtk_list_item_get_child(item);
  g_autofree char *number = g_strdup_printf("%u", i + 1);
  gtk_label_set_text(g_object_get_data(G_OBJECT(row), "number"), number);
  gtk_label_set_text(g_object_get_data(G_OBJECT(row), "title"), song->name);
  gtk_label_set_text(g_object_get_data(G_OBJECT(row), "artist"), song->artist);
#if GTK_CHECK_VERSION(4, 12, 0)
  g_autofree char *said = g_strdup_printf("%u, %s, %s", i + 1, song->name, song->artist);
  gtk_list_item_set_accessible_label(item, said);
#endif
}

static GtkWidget *move_row_label(GtkWidget *row, const char *part, GtkWidget *in, float align) {
  GtkWidget *l = gtk_label_new(NULL);
  gtk_label_set_xalign(GTK_LABEL(l), align);
  gtk_label_set_ellipsize(GTK_LABEL(l), PANGO_ELLIPSIZE_END);
  gtk_box_append(GTK_BOX(in), l);
  g_object_set_data(G_OBJECT(row), part, l);
  return l;
}
static void move_row_setup(GtkListItemFactory *f, GtkListItem *item, gpointer data) {
  (void)f;
  SongMove *m = data;
  GtkWidget *row = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 12);
  GtkWidget *number = move_row_label(row, "number", row, 1);
  gtk_label_set_ellipsize(GTK_LABEL(number), PANGO_ELLIPSIZE_NONE);
  gtk_label_set_width_chars(GTK_LABEL(number), m->rows->len > 999 ? 4 : m->rows->len > 99 ? 3 : 2);
  gtk_widget_add_css_class(number, "dim-label");
  gtk_widget_add_css_class(number, "numeric");
  GtkWidget *names = gtk_box_new(GTK_ORIENTATION_VERTICAL, 2);
  gtk_widget_set_hexpand(names, TRUE);
  gtk_widget_set_valign(names, GTK_ALIGN_CENTER);
  gtk_box_append(GTK_BOX(row), names);
  move_row_label(row, "title", names, 0);
  GtkWidget *artist = move_row_label(row, "artist", names, 0);
  gtk_widget_add_css_class(artist, "dim-label");
  gtk_widget_add_css_class(artist, "caption");
  gtk_list_item_set_child(item, row);
}
static void move_row_bind(GtkListItemFactory *f, GtkListItem *item, gpointer data) {
  (void)f;
  SongMove *m = data;
  g_ptr_array_add(m->shown, item);
  move_row_show(m, item);
}
static void move_row_unbind(GtkListItemFactory *f, GtkListItem *item, gpointer data) {
  (void)f;
  g_ptr_array_remove_fast(((SongMove *)data)->shown, item);
}

/* The number in the field, from 1, or 0 when it is no place in the playlist. */
static guint move_typed(SongMove *m) {
  const char *text = gtk_editable_get_text(GTK_EDITABLE(m->place));
  char *end;
  guint64 n = g_ascii_isdigit(*text) ? g_ascii_strtoull(text, &end, 10) : 0;
  return n && !*end && n <= m->rows->len ? (guint)n : 0;
}

static void move_list_to(SongMove *m, guint at) {
#if GTK_CHECK_VERSION(4, 12, 0)
  gtk_list_view_scroll_to(m->positions, at, GTK_LIST_SCROLL_NONE, NULL);
#else
  gtk_widget_activate_action(GTK_WIDGET(m->positions), "list.scroll-to-item", "u", at);
#endif
}

/* The list and the field show the same place, whichever was used. */
static void move_preview(SongMove *m, guint to) {
  if (m->saving || to >= m->rows->len) return;
  gboolean other = m->to != to;
  m->to = to;
  gtk_widget_set_sensitive(m->save, m->from != to);
  if (!other) return;
  for (guint i = 0; i < m->shown->len; i++) move_row_show(m, g_ptr_array_index(m->shown, i));
  gtk_single_selection_set_selected(m->choice, to);
  if (move_typed(m) != to + 1) gtk_spin_button_set_value(m->place, to + 1);
}
static void on_move_choice(GtkSingleSelection *choice, GParamSpec *p, gpointer data) {
  (void)p;
  move_preview(data, gtk_single_selection_get_selected(choice));
}
static void on_move_place(GtkEditable *place, gpointer data) {
  (void)place;
  SongMove *m = data;
  if (m->saving) return;
  guint n = move_typed(m);
  if (!n) { gtk_widget_set_sensitive(m->save, FALSE); return; }
  gboolean other = n - 1 != m->to;
  move_preview(m, n - 1);
  if (other) move_list_to(m, n - 1);
}

static char *move_request(SongMove *m) {
  g_autoptr(JsonNode) root = json_node_new(JSON_NODE_OBJECT);
  JsonObject *req = json_object_new();
  json_node_take_object(root, req);
  json_object_set_string_member(req, "action", "move");
  json_object_set_string_member(req, "id", m->id);
  json_object_set_int_member(req, "from", m->from);
  json_object_set_int_member(req, "to", m->to);
  JsonArray *ids = json_array_new();
  for (guint i = 0; i < m->rows->len; i++) {
    DzTrack *song = g_ptr_array_index(m->rows, i);
    json_array_add_string_element(ids, song->id);
  }
  json_object_set_array_member(req, "tracks", ids);
  return json_to_string(root, FALSE);
}

static void move_worker(GTask *task, gpointer src, gpointer data, GCancellable *stop) {
  (void)src;
  MoveJob *j = data;
  char *owner = DZListenerKey();
  gboolean active = owner && !g_strcmp0(owner, j->listener);
  if (owner) DZFree(owner);
  if (g_task_return_error_if_cancelled(task)) return;
  if (!active) {
    g_task_return_boolean(task, FALSE);
    return;
  }
  char *raw = DZPlaylistFormJSON(j->listener, j->request);
  j->reply = g_strdup(raw);
  if (raw) DZFree(raw);
  /* A browse supplies fresh display metadata, never a second write. */
  if (!g_cancellable_is_cancelled(stop)) {
    char *key = DZListenerKey();
    if (!g_strcmp0(key, j->listener)) {
      raw = DZPlaylistTracksJSON(j->id);
      j->browse = g_strdup(raw);
      if (raw) DZFree(raw);
    }
    if (key) DZFree(key);
  }
  g_task_return_boolean(task, TRUE);
}

/* Whether the playlist as it was read again has the songs of the reply, in that order. */
static gboolean move_read_is(const char *browse, JsonArray *order) {
  g_autoptr(JsonNode) root = browse ? json_from_string(browse, NULL) : NULL;
  JsonObject *page = root && JSON_NODE_HOLDS_OBJECT(root) ? json_node_get_object(root) : NULL;
  JsonArray *rows = shelf_array(page, "tracks");
  if (!rows || !order || json_object_has_member(page, "error") || !json_array_get_length(rows) ||
      json_array_get_length(rows) != json_array_get_length(order)) return FALSE;
  for (guint i = 0; i < json_array_get_length(rows); i++) {
    JsonNode *id = json_array_get_element(order, i), *row = json_array_get_element(rows, i);
    if (!id || json_node_get_value_type(id) != G_TYPE_STRING || !row || !JSON_NODE_HOLDS_OBJECT(row) ||
        g_strcmp0(json_node_get_string(id), form_string(json_node_get_object(row), "id"))) return FALSE;
  }
  return TRUE;
}

/* An OK alone, or a browse matching after a lost reply, is insufficient.
 * Keep the original table on failed or conflicting reads and retire editing. */
static gboolean move_verified(SongMove *m, JsonObject *reply, const char *browse) {
  if (!reply || json_object_has_member(reply, "error") ||
      g_strcmp0(form_string(reply, "status"), "ok") ||
      g_strcmp0(form_string(reply, "id"), m->id)) return FALSE;
  JsonArray *order = shelf_array(reply, "order");
  if (!order || json_array_get_length(order) != m->rows->len || !move_read_is(browse, order)) return FALSE;
  for (guint i = 0; i < m->rows->len; i++)
    if (g_strcmp0(move_song(m, i)->id, json_array_get_string_element(order, i))) return FALSE;
  return TRUE;
}

static void move_done(GObject *src, GAsyncResult *result, gpointer data) {
  (void)src;
  g_autoptr(AdwDialog) dialog = data;
  if (task_is_stale(result) || APP->order_dialog != dialog) return;
  SongMove *m = g_object_get_data(G_OBJECT(dialog), "song-move");
  MoveJob *j = g_task_get_task_data(G_TASK(result));
  if (!g_task_propagate_boolean(G_TASK(result), NULL) || !move_current(m)) {
    order_retire(APP, m->list);
    return;
  }
  g_autoptr(JsonNode) root = j->reply ? json_from_string(j->reply, NULL) : NULL;
  JsonObject *reply = root && JSON_NODE_HOLDS_OBJECT(root) ? json_node_get_object(root) : NULL;
  const char *status = form_string(reply, "status");
  gboolean verified = move_verified(m, reply, j->browse);
  order_retire(APP, m->list);
  if (verified) {
    /* Replace the rows without touching the live queue or its cursor. */
    if (list_fill(APP, m->page, j->browse)) {
      m->list->order_ready = TRUE;
#if GTK_CHECK_VERSION(4, 12, 0)
      gtk_column_view_scroll_to(m->list->view, m->to, NULL, GTK_LIST_SCROLL_FOCUS, NULL);
#endif
    }
    return;
  }
  if (!g_strcmp0(status, "listener")) return;
  if (!g_strcmp0(status, "differs") && move_read_is(j->browse, shelf_array(reply, "order")) &&
      list_fill(APP, m->page, j->browse)) {
    m->list->order_ready = TRUE;
    toast(APP, _("The order on Deezer may differ from the one you chose. This is the order there now."));
    return;
  }
  if (!g_strcmp0(status, "readonly"))
    toast(APP, _("You can’t edit this playlist."));
  else if (!g_strcmp0(status, "repeated"))
    toast(APP, _("You can’t move songs in a playlist with repeated tracks."));
  else if (!g_strcmp0(status, "changed") || !g_strcmp0(status, "limit") ||
           !g_strcmp0(status, "differs") || !g_strcmp0(status, "ok"))
    toast(APP, _("The playlist changed. Reopen it to check the order."));
  else
    toast(APP, _("Check Playlists before trying again. Deezer didn’t confirm the change."));
}

static void move_save(GtkButton *button, gpointer data) {
  SongMove *m = data;
  if (m->saving || m->to == m->from || m->to >= m->rows->len || !move_typed(m)) return;
  if (!move_current(m)) { move_dismiss(APP); return; }
  m->saving = TRUE;
  gtk_widget_set_sensitive(GTK_WIDGET(button), FALSE);
  gtk_widget_set_sensitive(GTK_WIDGET(m->positions), FALSE);
  gtk_widget_set_sensitive(GTK_WIDGET(m->place), FALSE);
  GtkWidget *spinner = gtk_spinner_new();
  gtk_spinner_start(GTK_SPINNER(spinner));
  gtk_button_set_child(button, spinner);
  gtk_accessible_update_property(GTK_ACCESSIBLE(button), GTK_ACCESSIBLE_PROPERTY_LABEL, _("Saving…"), -1);
  adw_dialog_set_can_close(m->dialog, FALSE);
  MoveJob *j = g_new0(MoveJob, 1);
  j->listener = g_strdup(m->listener);
  j->id = g_strdup(m->id);
  j->request = move_request(m);
  GTask *task = g_task_new(NULL, m->approval, move_done, g_object_ref(m->dialog));
  task_for_listener(task);
  g_task_set_task_data(task, j, move_job_free);
  g_task_run_in_thread(task, move_worker);
  g_object_unref(task);
}

static void move_present(SongMove *m) {
  AdwDialog *d = m->dialog = APP->order_dialog = ADW_DIALOG(adw_dialog_new());
  g_object_set_data_full(G_OBJECT(d), "song-move", m, move_free);
  g_signal_connect(d, "closed", G_CALLBACK(move_closed), APP);
  adw_dialog_set_title(d, _("Move song"));
  adw_dialog_set_content_width(d, 440);
  adw_dialog_set_content_height(d, 520);
  AdwToolbarView *tv = ADW_TOOLBAR_VIEW(adw_toolbar_view_new());
  GtkWidget *header = adw_header_bar_new();
  m->save = gtk_button_new_with_label(_("Save"));
  gtk_widget_add_css_class(m->save, "suggested-action");
  gtk_widget_set_sensitive(m->save, FALSE);
  adw_header_bar_pack_end(ADW_HEADER_BAR(header), m->save);
  g_signal_connect(m->save, "clicked", G_CALLBACK(move_save), m);
  adw_toolbar_view_add_top_bar(tv, header);

  GtkWidget *box = gtk_box_new(GTK_ORIENTATION_VERTICAL, 12);
  gtk_widget_set_margin_start(box, 12);
  gtk_widget_set_margin_end(box, 12);
  gtk_widget_set_margin_top(box, 12);
  gtk_widget_set_margin_bottom(box, 12);
  DzTrack *song = move_song(m, m->from);
  g_autofree char *hint = g_strdup_printf(_("Select the new position for “%s”."), song->name);
  GtkWidget *prompt = gtk_label_new(hint);
  gtk_label_set_wrap(GTK_LABEL(prompt), TRUE);
  gtk_label_set_wrap_mode(GTK_LABEL(prompt), PANGO_WRAP_WORD_CHAR);
  gtk_label_set_lines(GTK_LABEL(prompt), 2);
  gtk_label_set_ellipsize(GTK_LABEL(prompt), PANGO_ELLIPSIZE_END);
  gtk_box_append(GTK_BOX(box), prompt);

  GtkWidget *line = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 12);
  GtkWidget *what = gtk_label_new(_("New position"));
  gtk_label_set_xalign(GTK_LABEL(what), 0);
  gtk_widget_set_hexpand(what, TRUE);
  m->place = GTK_SPIN_BUTTON(gtk_spin_button_new_with_range(1, m->rows->len, 1));
  gtk_spin_button_set_numeric(m->place, TRUE);
  gtk_spin_button_set_value(m->place, m->from + 1);
  gtk_accessible_update_property(GTK_ACCESSIBLE(m->place), GTK_ACCESSIBLE_PROPERTY_LABEL, _("New position"), -1);
  gtk_box_append(GTK_BOX(line), what);
  gtk_box_append(GTK_BOX(line), GTK_WIDGET(m->place));
  gtk_box_append(GTK_BOX(box), line);

  GListStore *songs = g_list_store_new(G_OBJECT_TYPE(song));
  g_list_store_splice(songs, 0, 0, m->rows->pdata, m->rows->len);
  m->choice = gtk_single_selection_new(G_LIST_MODEL(songs));
  gtk_single_selection_set_selected(m->choice, m->from);
  GtkListItemFactory *rows = gtk_signal_list_item_factory_new();
  g_signal_connect(rows, "setup", G_CALLBACK(move_row_setup), m);
  g_signal_connect(rows, "bind", G_CALLBACK(move_row_bind), m);
  g_signal_connect(rows, "unbind", G_CALLBACK(move_row_unbind), m);
  m->positions = GTK_LIST_VIEW(gtk_list_view_new(GTK_SELECTION_MODEL(m->choice), rows));
  gtk_list_view_set_show_separators(m->positions, TRUE);
  gtk_widget_add_css_class(GTK_WIDGET(m->positions), "rich-list");
  GtkWidget *scroll = gtk_scrolled_window_new();
  gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
  gtk_widget_set_vexpand(scroll, TRUE);
  gtk_widget_add_css_class(scroll, "card");
  gtk_widget_set_overflow(scroll, GTK_OVERFLOW_HIDDEN);
  gtk_scrolled_window_set_child(GTK_SCROLLED_WINDOW(scroll), GTK_WIDGET(m->positions));
  gtk_box_append(GTK_BOX(box), scroll);
  adw_toolbar_view_set_content(tv, box);
  adw_dialog_set_child(d, GTK_WIDGET(tv));
  g_signal_connect(m->choice, "notify::selected", G_CALLBACK(on_move_choice), m);
  g_signal_connect(m->place, "changed", G_CALLBACK(on_move_place), m);
#if GTK_CHECK_VERSION(4, 12, 0)
  gtk_list_view_scroll_to(m->positions, m->from, GTK_LIST_SCROLL_FOCUS, NULL);
#else
  move_list_to(m, m->from);
#endif
  adw_dialog_set_focus(d, GTK_WIDGET(m->positions));
  dialog_present(d, GTK_WIDGET(APP->win));
}

static gboolean move_collect(GtkMenuButton *mb, SongMove *m, gboolean *repeated) {
  DzTrack *source = g_object_get_data(G_OBJECT(mb), "move-row");
  ListPage *l = m->list = order_list(APP);
  if (!source || !l) return FALSE;
  guint count = g_list_model_get_n_items(G_LIST_MODEL(l->rows));
  gboolean found = FALSE;
  g_autoptr(GHashTable) ids = g_hash_table_new(g_str_hash, g_str_equal);
  for (guint i = 0; i < count; i++) {
    DzTrack *row = g_list_model_get_item(G_LIST_MODEL(l->rows), i);
    g_ptr_array_add(m->rows, row);
    if (!order_valid_id(row->id)) return FALSE;
    if (row == source) { found = TRUE; m->from = m->to = i; }
    if (!g_hash_table_add(ids, row->id)) *repeated = TRUE;
  }
  return found;
}

static SongMove *move_snapshot(GtkMenuButton *mb, gboolean *repeated) {
  SongMove *m = g_new0(SongMove, 1);
  m->rows = g_ptr_array_new_with_free_func(g_object_unref);
  m->shown = g_ptr_array_new();
  m->approval = g_cancellable_new();
  *repeated = FALSE;
  if (!move_collect(mb, m, repeated)) {
    move_free(m);
    return NULL;
  }
  m->page = g_object_ref(adw_navigation_view_get_visible_page(APP->nav));
  m->id = g_strdup(m->list->id);
  m->listener = g_strdup(APP->listener_key);
  return m;
}

static void move_menu(GtkMenuButton *mb) {
  GtkWidget *button = g_object_get_data(G_OBJECT(mb), "move-action");
  gboolean repeated = FALSE;
  SongMove *m = move_snapshot(mb, &repeated);
  g_object_set_data(G_OBJECT(mb), "move-revision", m ? order_stamp(APP, m->list) : NULL);
  gtk_widget_set_visible(button, m && !repeated);
  gtk_widget_set_visible(g_object_get_data(G_OBJECT(mb), "move-repeat"), m && repeated);
  if (m) move_free(m);
}

static void on_tm_move(GtkButton *button, gpointer data) {
  GtkMenuButton *mb = data;
  ListPage *l = order_list(APP);
  if (APP->order_dialog || !gtk_widget_get_visible(GTK_WIDGET(button)) || !l ||
      g_object_get_data(G_OBJECT(mb), "move-revision") != order_stamp(APP, l)) return;
  gboolean repeated;
  SongMove *m = move_snapshot(mb, &repeated);
  tm_popdown(mb);
  if (!m) return;
  if (repeated) { move_free(m); return; }
  move_present(m);
}
