/* Saved collections share one engine job. The dialog owns the quote and
 * the poller, never the download. Only the GTK thread touches its widgets. */
typedef struct {
  AdwDialog *dialog;
  GtkBox *actions, *lists;
  GtkLabel *status;
  GtkWidget *notice; /* keep playback feedback separate from the transfer poll */
  GtkProgressBar *bar;
  char *owner, *job, *intent, *shortage, *queued;
  guint timer;
  gboolean closed, waiting, active, cold, polling, removing, checking;
} SavedView;

typedef struct {
  char *owner, *request, *reply, *snapshot;
  gboolean read_list, playback;
} SavedCall;

static void saved_send(SavedView *v, char *request, gboolean read_list);
static void show_no_internet(App *a);

static gboolean saved_valid(SavedView *v) {
  if (!v || v->closed || APP->switching || APP->login_busy) return FALSE;
  char *owner = DZOfflineListenerKey();
  gboolean same = owner && *owner && !g_strcmp0(owner, v->owner);
  if (owner) DZFree(owner);
  return same;
}

static void saved_free(gpointer data) {
  SavedView *v = data;
  g_free(v->owner);
  g_free(v->job);
  g_free(v->intent);
  g_free(v->shortage);
  g_free(v->queued);
  if (v->timer) g_source_remove(v->timer);
  g_free(v);
}

static void saved_closed(AdwDialog *dialog, gpointer data) {
  SavedView *v = data;
  gboolean refresh = saved_valid(v);
  v->closed = TRUE;
  if (v->timer) { g_source_remove(v->timer); v->timer = 0; }
  if (APP->saved_dialog == dialog) g_clear_weak_pointer(&APP->saved_dialog);
  if (refresh && v->cold && DZOfflineMode()) show_no_internet(APP);
}

static void saved_call_free(gpointer data) {
  SavedCall *x = data;
  g_free(x->owner);
  g_free(x->request);
  if (x->reply) DZFree(x->reply);
  if (x->snapshot) DZFree(x->snapshot);
  g_free(x);
}

static JsonObject *saved_parse(JsonParser *p, const char *text) {
  if (!text || !json_parser_load_from_data(p, text, -1, NULL)) return NULL;
  JsonNode *n = json_parser_get_root(p);
  return n && JSON_NODE_HOLDS_OBJECT(n) ? json_node_get_object(n) : NULL;
}

static void saved_worker(GTask *task, gpointer src, gpointer data, GCancellable *cancel) {
  (void)src; (void)cancel;
  SavedCall *x = data;
  x->reply = DZOfflineCollectionsJSON(x->owner, x->request);
  if (x->playback) {
    g_task_return_boolean(task, TRUE);
    return;
  }
  g_autoptr(JsonParser) parser = json_parser_new();
  const char *status = form_string(saved_parse(parser, x->reply), "status");
  /* Read after observing completion, even if it happened during reattachment. */
  if (x->read_list || (g_strcmp0(status, "estimate") && g_strcmp0(status, "download")))
    x->snapshot = DZOfflineCollectionsJSON(x->owner, "{\"action\":\"list\"}");
  g_task_return_boolean(task, TRUE);
}

static char *saved_request(const char *action, JsonObject *source, const char *job) {
  g_autoptr(JsonNode) root = json_node_new(JSON_NODE_OBJECT);
  JsonObject *o = json_object_new();
  json_node_take_object(root, o);
  json_object_set_string_member(o, "action", action);
  if (job) json_object_set_string_member(o, "job", job);
  const char *fields[] = {"kind", "id", "title", "cover", NULL};
  for (int i = 0; source && fields[i]; i++) {
    const char *value = form_string(source, fields[i]);
    if (value && *value) json_object_set_string_member(o, fields[i], value);
  }
  return json_to_string(root, FALSE);
}

static void saved_run(GtkButton *button, gpointer data) {
  SavedView *v = data;
  const char *request = g_object_get_data(G_OBJECT(button), "request");
  if (request) saved_send(v, g_strdup(request), FALSE);
}

static GtkWidget *saved_action(GtkBox *box, const char *label, SavedView *v, char *request) {
  GtkWidget *button = gtk_button_new_with_label(label);
  g_object_set_data_full(G_OBJECT(button), "request", request, g_free);
  g_signal_connect(button, "clicked", G_CALLBACK(saved_run), v);
  gtk_box_append(box, button);
  return button;
}

static void saved_clear(GtkBox *box) {
  GtkWidget *child;
  while ((child = gtk_widget_get_first_child(GTK_WIDGET(box)))) gtk_box_remove(box, child);
}

/* Playback owns a separate list read. A terminal download poll may rebuild the
 * expander and destroy the original button before this task returns. */
typedef struct {
  JsonObject *shown;
  int row, local_index, native_index, finished;
  guint play_gen, queue_revision, listener_gen;
  gint64 version;
  gboolean synced;
} SavedSelection;

static void saved_queue_changed(GListModel *store, guint at, guint removed, guint added, gpointer data) {
  (void)store; (void)at; (void)removed; (void)added;
  ((App *)data)->queue_revision++;
}

static gboolean saved_queue_idle(App *a) {
  return !a->queue_edit_busy && !a->pending_starts && !a->flow_loading &&
         !a->flow_opening && !dz_routed();
}

static void saved_selection_free(SavedSelection *s) {
  json_object_unref(s->shown);
  g_free(s);
}
G_DEFINE_AUTOPTR_CLEANUP_FUNC(SavedSelection, saved_selection_free)

/* Find the exact source first. Never substitute the next list or the first
 * occurrence of an ID. Check pending rows too: they can become available. */
static GPtrArray *saved_resolve(JsonArray *lists, const char *owner, JsonObject *shown,
                                int row, int *position) {
  if (!lists || row < 0 || !owner || !*owner ||
      g_strcmp0(form_string(shown, "listener"), owner)) return NULL;
  const char *kind = form_string(shown, "kind"), *key = form_string(shown, "id");
  if (!kind || !*kind || !key || !*key) return NULL;
  JsonObject *match = NULL;
  for (guint i = 0; i < json_array_get_length(lists); i++) {
    JsonObject *candidate = json_array_get_object_element(lists, i);
    if (!candidate || g_strcmp0(form_string(candidate, "listener"), owner)) return NULL;
    if (!g_strcmp0(kind, form_string(candidate, "kind")) &&
        !g_strcmp0(key, form_string(candidate, "id"))) {
      if (match) return NULL;
      match = candidate;
    }
  }
  JsonArray *before = shelf_array(shown, "tracks"), *after = shelf_array(match, "tracks");
  if (!before || !after || json_array_get_length(before) != json_array_get_length(after) ||
      (guint)row >= json_array_get_length(before) ||
      jint(json_array_get_object_element(before, row), "bytes") <= 0) return NULL;

  g_autoptr(GPtrArray) songs = g_ptr_array_new_with_free_func(g_object_unref);
  int selected = -1;
  for (guint i = 0; i < json_array_get_length(after); i++) {
    JsonObject *t = json_array_get_object_element(after, i);
    const char *old_id = form_string(json_array_get_object_element(before, i), "id");
    if (!old_id || !*old_id || g_strcmp0(old_id, form_string(t, "id"))) return NULL;
    if (jint(t, "bytes") <= 0) continue;
    if (i == (guint)row) selected = (int)songs->len;
    g_autofree char *id = jstr(t, "id"), *title = jstr(t, "title"), *artist = jstr(t, "artist");
    g_ptr_array_add(songs, dz_track_new(id, *title ? title : id, artist, "", "",
                                                jint(t, "durationMs"), "", FALSE));
  }
  if (selected < 0) return NULL;
  *position = selected;
  return g_steal_pointer(&songs);
}

static void saved_render_lists(SavedView *v, JsonObject *snapshot);

static void saved_checked(GObject *src, GAsyncResult *result, gpointer data) {
  g_autoptr(SavedSelection) s = data;
  SavedView *v = g_object_get_data(src, "saved");
  SavedCall *x = g_task_get_task_data(G_TASK(result));
  v->checking = FALSE;
  if (!saved_valid(v) || s->listener_gen != APP->listener_gen) {
    if (!v->closed) dialog_dismiss(v->dialog);
    return;
  }
  g_autoptr(JsonParser) parser = json_parser_new();
  JsonObject *reply = saved_parse(parser, x->reply);
  const char *status = form_string(reply, "status");
  if (!g_strcmp0(status, "listener")) {
    dialog_dismiss(v->dialog);
    return;
  }
  JsonArray *lists = !g_strcmp0(status, "ok") ? shelf_array(reply, "collections") : NULL;
  int index = -1;
  g_autoptr(GPtrArray) queue = saved_resolve(lists, v->owner, s->shown, s->row, &index);
  if (queue && saved_queue_idle(APP) && APP->episode_gen == s->play_gen &&
      APP->queue_revision == s->queue_revision && APP->current_index == s->local_index &&
      APP->queue_synced == s->synced && DZQueueIndex() == s->native_index &&
      DZFinishedCount() == s->finished && DZQueueVersion() == s->version && saved_valid(v)) {
    play_tracks(APP, queue, index);
    adw_dialog_close(v->dialog);
    return;
  }

  saved_render_lists(v, reply);
  gtk_widget_set_sensitive(GTK_WIDGET(v->lists), !v->waiting && !v->checking);
  gtk_widget_set_visible(v->notice, lists != NULL);
}

static void saved_play(GtkButton *button, gpointer data) {
  SavedView *v = data;
  JsonObject *shown = g_object_get_data(G_OBJECT(button), "collection");
  if (!shown || !saved_valid(v) || v->checking || v->removing || (v->waiting && !v->polling)) return;
  if (!saved_queue_idle(APP)) {
    gtk_widget_set_visible(v->notice, TRUE);
    return;
  }

  gtk_widget_set_visible(v->notice, FALSE);
  v->checking = TRUE;
  gtk_widget_set_sensitive(GTK_WIDGET(v->lists), FALSE);
  SavedSelection *s = g_new0(SavedSelection, 1);
  s->shown = json_object_ref(shown);
  s->row = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(button), "position"));
  s->local_index = APP->current_index;
  s->native_index = DZQueueIndex();
  s->version = DZQueueVersion();
  s->finished = DZFinishedCount();
  s->synced = APP->queue_synced;
  s->play_gen = APP->episode_gen;
  s->queue_revision = APP->queue_revision;
  s->listener_gen = APP->listener_gen;

  SavedCall *x = g_new0(SavedCall, 1);
  x->owner = g_strdup(v->owner);
  x->playback = TRUE;
  x->request = saved_request("list", NULL, NULL);
  GTask *task = g_task_new(v->dialog, NULL, saved_checked, s);
  g_task_set_task_data(task, x, saved_call_free);
  g_task_run_in_thread(task, saved_worker);
  g_object_unref(task);
}

static void saved_remove_answer(AdwAlertDialog *alert, const char *response, gpointer data) {
  (void)data;
  AdwDialog *dialog = g_object_get_data(G_OBJECT(alert), "parent-view");
  SavedView *v = g_object_get_data(G_OBJECT(dialog), "saved");
  if (!g_strcmp0(response, "remove") && saved_valid(v) && !v->checking && !v->active && !v->waiting) {
    v->removing = TRUE;
    adw_dialog_set_can_close(v->dialog, FALSE);
    saved_send(v, g_strdup(g_object_get_data(G_OBJECT(alert), "request")), FALSE);
  }
}

static void saved_remove(GtkButton *button, gpointer data) {
  SavedView *v = data;
  AdwAlertDialog *alert = ADW_ALERT_DIALOG(adw_alert_dialog_new(_("Remove saved list?"),
      g_object_get_data(G_OBJECT(button), "name")));
  adw_alert_dialog_set_body_use_markup(alert, FALSE);
  adw_alert_dialog_add_responses(alert, "cancel", _("Cancel"), "remove", _("Remove offline copy"), NULL);
  adw_alert_dialog_set_response_appearance(alert, "remove", ADW_RESPONSE_DESTRUCTIVE);
  adw_alert_dialog_set_default_response(alert, "cancel");
  adw_alert_dialog_set_close_response(alert, "cancel");
  g_object_set_data_full(G_OBJECT(alert), "request",
                         g_strdup(g_object_get_data(G_OBJECT(button), "request")), g_free);
  g_object_set_data_full(G_OBJECT(alert), "parent-view", g_object_ref(v->dialog), g_object_unref);
  g_signal_connect(alert, "response", G_CALLBACK(saved_remove_answer), NULL);
  adw_dialog_present(ADW_DIALOG(alert), GTK_WIDGET(v->dialog));
}

static const char *saved_name(JsonObject *source) {
  if (!g_strcmp0(form_string(source, "kind"), "liked")) return _("Liked Songs");
  const char *title = form_string(source, "title");
  return title && *title ? title : form_string(source, "id");
}

static void saved_play_button(GtkWidget *button, SavedView *v, JsonObject *list, int index) {
  g_object_set_data_full(G_OBJECT(button), "collection", json_object_ref(list), (GDestroyNotify)json_object_unref);
  g_object_set_data(G_OBJECT(button), "position", GINT_TO_POINTER(index));
  g_signal_connect(button, "clicked", G_CALLBACK(saved_play), v);
}

/* Expand on demand. A long Liked Songs list should not allocate a widget
 * for each song merely because the listener opened the library. */
static void saved_expand(AdwExpanderRow *row, GParamSpec *ps, gpointer data) {
  (void)ps;
  if (!adw_expander_row_get_expanded(row) || g_object_get_data(G_OBJECT(row), "loaded")) return;
  g_object_set_data(G_OBJECT(row), "loaded", GINT_TO_POINTER(1));
  JsonObject *list = g_object_get_data(G_OBJECT(row), "collection");
  JsonArray *tracks = shelf_array(list, "tracks");
  for (guint i = 0; i < json_array_get_length(tracks); i++) {
    JsonObject *t = json_array_get_object_element(tracks, i);
    g_autofree char *title = jstr(t, "title"), *artist = jstr(t, "artist"), *id = jstr(t, "id");
    GtkWidget *line = adw_action_row_new();
    adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(line), FALSE);
    adw_preferences_row_set_title(ADW_PREFERENCES_ROW(line), *title ? title : id);
    adw_action_row_set_subtitle(ADW_ACTION_ROW(line), artist);
    if (*id && jint(t, "bytes") > 0) {
      GtkWidget *play = gtk_button_new_from_icon_name("media-playback-start-symbolic");
      set_hint(play, _("Play now"));
      gtk_widget_set_valign(play, GTK_ALIGN_CENTER);
      gtk_widget_add_css_class(play, "flat");
      saved_play_button(play, data, list, (int)i);
      adw_action_row_add_suffix(ADW_ACTION_ROW(line), play);
      adw_action_row_set_activatable_widget(ADW_ACTION_ROW(line), play);
    } else {
      adw_action_row_add_suffix(ADW_ACTION_ROW(line), gtk_label_new(_("Pending")));
    }
    adw_expander_row_add_row(row, line);
  }
}

static void saved_collection(SavedView *v, JsonObject *list) {
  JsonArray *tracks = shelf_array(list, "tracks");
  if (!tracks || g_strcmp0(form_string(list, "listener"), v->owner)) return;
  guint n = json_array_get_length(tracks);
  int first = -1;
  guint playable = 0;
  for (guint i = 0; i < n; i++) {
    JsonObject *t = json_array_get_object_element(tracks, i);
    const char *id = form_string(t, "id");
    if (id && *id && jint(t, "bytes") > 0) {
      if (first < 0) first = (int)i;
      playable++;
    }
  }
  GtkWidget *group = gtk_list_box_new();
  gtk_widget_add_css_class(group, "boxed-list");
  gtk_list_box_set_selection_mode(GTK_LIST_BOX(group), GTK_SELECTION_NONE);
  GtkWidget *row = adw_expander_row_new();
  adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(row), FALSE);
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), saved_name(list));
  g_autofree char *summary = g_strdup_printf(_("%u of %u tracks available"), playable, n);
  adw_expander_row_set_subtitle(ADW_EXPANDER_ROW(row), summary);
  g_object_set_data_full(G_OBJECT(row), "collection", json_object_ref(list), (GDestroyNotify)json_object_unref);
  g_signal_connect(row, "notify::expanded", G_CALLBACK(saved_expand), v);
  gtk_list_box_append(GTK_LIST_BOX(group), row);
  gtk_box_append(v->lists, group);

  GtkBox *buttons = GTK_BOX(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8));
  GtkWidget *play = gtk_button_new_with_label(_("Play now"));
  gtk_widget_set_sensitive(play, playable > 0);
  saved_play_button(play, v, list, first);
  gtk_box_append(buttons, play);
  if (!v->cold && !v->active && APP->premium)
    saved_action(buttons, _("Refresh"), v, saved_request("prepare", list, NULL));
  if (!v->active) {
    GtkWidget *remove = gtk_button_new_from_icon_name("user-trash-symbolic");
    set_hint(remove, _("Remove offline copy"));
    g_object_set_data_full(G_OBJECT(remove), "name", g_strdup(saved_name(list)), g_free);
    g_object_set_data_full(G_OBJECT(remove), "request", saved_request("forget", list, NULL), g_free);
    g_signal_connect(remove, "clicked", G_CALLBACK(saved_remove), v);
    gtk_box_append(buttons, remove);
  }
  gtk_box_append(v->lists, GTK_WIDGET(buttons));
}

static gboolean saved_poll(gpointer data) {
  SavedView *v = data;
  v->timer = 0;
  v->polling = TRUE;
  if (!v->waiting) saved_send(v, saved_request("status", NULL, v->job), FALSE);
  return G_SOURCE_REMOVE;
}

static const char *saved_message(const char *state) {
  if (!g_strcmp0(state, "idle") || !g_strcmp0(state, "ok")) return "";
  if (!g_strcmp0(state, "complete")) return _("Saved for offline");
  if (!g_strcmp0(state, "cancelled")) return _("Download cancelled");
  if (!g_strcmp0(state, "disabled")) return _("Enable the media cache in Settings.");
  if (!g_strcmp0(state, "full")) return _("Not enough cache space");
  if (!g_strcmp0(state, "busy")) return _("Another download is running.");
  if (!g_strcmp0(state, "network") || !g_strcmp0(state, "offline")) return _("No Internet Connection");
  return _("Download failed. Check the saved list before trying again.");
}

static void saved_status(SavedView *v, JsonObject *reply) {
  const char *state = form_string(reply, "status"), *job = form_string(reply, "job");
  JsonObject *source = form_object(reply, "source");
  JsonObject *quote = form_object(reply, "estimate");
  JsonObject *progress = form_object(reply, "progress");
  gboolean preparing = !g_strcmp0(state, "estimate"), downloading = !g_strcmp0(state, "download");
  gboolean ready = !g_strcmp0(state, "ready") && quote;
  v->active = (preparing || downloading || ready) && job && *job && source;
  g_free(v->job);
  v->job = v->active ? g_strdup(job) : NULL;
  /* Keep focus on Cancel while polling. Never transfer an approval to a
   * different token, even if both estimates describe the same playlist. */
  GtkWidget *first = gtk_widget_get_first_child(GTK_WIDGET(v->actions));
  gboolean keep_cancel = v->active && !ready && first &&
      first == gtk_widget_get_last_child(GTK_WIDGET(v->actions)) &&
      !g_strcmp0(g_object_get_data(G_OBJECT(v->actions), "job"), job);
  if (!keep_cancel) saved_clear(v->actions);
  g_object_set_data_full(G_OBJECT(v->actions), "job", g_strdup(job), g_free);
  gtk_widget_set_visible(GTK_WIDGET(v->bar), downloading);
  g_autoptr(GString) label = g_string_new(NULL);
  if (source && saved_name(source)) g_string_append_printf(label, "%s\n", saved_name(source));
  if (ready && v->active) {
    gint64 required = jint(quote, "required"), available = jint(quote, "available");
    g_autofree char *need = g_format_size(required), *space = g_format_size(available);
    g_string_append_printf(label, _("%d tracks · %d cached · %d missing"),
        (int)jint(quote,"rows"), (int)jint(quote,"cached"), (int)jint(quote,"missing"));
    g_string_append_c(label, '\n');
    g_string_append_printf(label, _("%s needed · %s available"), need, space);
    JsonArray *skip = shelf_array(quote, "skipped");
    if (skip && json_array_get_length(skip)) {
      g_string_append_printf(label, "\n%s ", _("Skipped tracks"));
      for (guint i = 0; i < json_array_get_length(skip); i++) {
        if (i) g_string_append(label, ", ");
        g_string_append(label, json_array_get_string_element(skip, i));
      }
    }
    if (required > available) {
      g_string_append_printf(label, "\n%s", _("Not enough cache space"));
      char *cancel = saved_request("cancel", NULL, job);
      v->shortage = g_strdup(label->str);
      gtk_label_set_text(v->status, label->str);
      gtk_widget_set_visible(GTK_WIDGET(v->status), TRUE);
      saved_send(v, cancel, FALSE);
      return;
    }
    GtkWidget *approve = saved_action(v->actions, _("Download"), v, saved_request("start", NULL, job));
    gtk_widget_add_css_class(approve, "suggested-action");
  } else if (preparing) {
    g_string_append(label, _("Checking download size…"));
  } else if (downloading) {
    gint64 total = jint(progress, "total"), done = jint(progress, "completed");
    gint64 bytes = jint(progress, "downloaded") + jint(progress, "inFlight");
    g_autofree char *size = g_format_size(bytes);
    g_string_append_printf(label, _("%d of %d tracks · %s"), (int)done, (int)total, size);
    gtk_progress_bar_set_fraction(v->bar, total > 0 ? CLAMP((double)done / total, 0, 1) : 0);
  } else {
    g_string_append(label, saved_message(state));
  }
  if (jint(progress, "skipped") > 0)
    g_string_append_printf(label, "\n%s %d", _("Skipped tracks"), (int)jint(progress, "skipped"));
  if (v->shortage && !g_strcmp0(state, "cancelled")) g_string_assign(label, v->shortage);
  g_clear_pointer(&v->shortage, g_free);
  gtk_label_set_text(v->status, label->str);
  gtk_widget_set_visible(GTK_WIDGET(v->status), label->len > 0);
  if (v->active && !keep_cancel)
    saved_action(v->actions, _("Cancel"), v, saved_request("cancel", NULL, job));
  if (v->active && !ready) v->timer = g_timeout_add(550, saved_poll, v);
}

static void saved_render_lists(SavedView *v, JsonObject *snapshot) {
  JsonArray *lists = shelf_array(snapshot, "collections");
  saved_clear(v->lists);
  if (lists && !g_strcmp0(form_string(snapshot, "status"), "ok")) {
    for (guint i = 0; i < json_array_get_length(lists); i++)
      saved_collection(v, json_array_get_object_element(lists, i));
    if (!json_array_get_length(lists) && !v->active)
      gtk_box_append(v->lists, impex_label(_("No saved collections"), FALSE, TRUE));
  } else {
    gtk_label_set_text(v->status, saved_message(form_string(snapshot, "status")));
    gtk_widget_set_visible(GTK_WIDGET(v->status), TRUE);
  }
}

static void saved_done(GObject *src, GAsyncResult *res, gpointer data) {
  (void)data;
  SavedView *v = g_object_get_data(src, "saved");
  SavedCall *x = g_task_get_task_data(G_TASK(res));
  if (!saved_valid(v)) {
    if (!v->closed) dialog_dismiss(v->dialog);
    return;
  }
  v->waiting = v->polling = FALSE;
  if (v->removing) {
    v->removing = FALSE;
    adw_dialog_set_can_close(v->dialog, TRUE);
  }
  if (v->queued) {
    saved_send(v, g_steal_pointer(&v->queued), FALSE);
    return;
  }
  g_autoptr(JsonParser) parser = json_parser_new();
  JsonObject *reply = saved_parse(parser, x->reply);
  const char *state = form_string(reply, "status");
  if (v->intent) {
    /* A status lookup can find a quote for a different album. Only the
     * library may resume an arbitrary job. A detail page owns its source. */
    if (!g_strcmp0(state, "estimate") || !g_strcmp0(state, "download") || !g_strcmp0(state, "ready")) {
      g_autoptr(JsonParser) input = json_parser_new();
      JsonObject *wanted = saved_parse(input, v->intent);
      JsonObject *actual = form_object(reply, "source");
      if (!actual || g_strcmp0(form_string(wanted, "kind"), form_string(actual, "kind")) ||
          (g_strcmp0(form_string(wanted, "kind"), "liked") &&
           g_strcmp0(form_string(wanted, "id"), form_string(actual, "id")))) {
        gtk_label_set_text(v->status, _("Another download is running."));
        g_clear_pointer(&v->intent, g_free);
        return;
      }
    }
    char *intent = g_steal_pointer(&v->intent);
    if (!g_strcmp0(state, "idle") || (form_string(reply, "job") &&
        g_strcmp0(state, "download") && g_strcmp0(state, "estimate") && g_strcmp0(state, "ready"))) {
      saved_send(v, intent, TRUE);
      return;
    }
    g_free(intent);
  }
  saved_status(v, reply);
  if (x->snapshot) saved_render_lists(v, saved_parse(parser, x->snapshot));
  gtk_widget_set_sensitive(GTK_WIDGET(v->lists), !v->waiting && !v->checking);
  gtk_widget_set_sensitive(GTK_WIDGET(v->actions), !v->waiting);
}

static void saved_send(SavedView *v, char *request, gboolean read_list) {
  if (!saved_valid(v)) {
    g_free(request);
    if (!v->closed) dialog_dismiss(v->dialog);
    return;
  }
  if (v->waiting) {
    /* Cancel may arrive during a status read. Keep its exact token. */
    if (v->polling && !v->queued) v->queued = request;
    else g_free(request);
    return;
  }
  if (v->timer) { g_source_remove(v->timer); v->timer = 0; }
  v->waiting = TRUE;
  if (!v->polling) {
    gtk_widget_set_visible(v->notice, FALSE);
    gtk_widget_set_sensitive(GTK_WIDGET(v->actions), FALSE);
    gtk_widget_set_sensitive(GTK_WIDGET(v->lists), FALSE);
  }
  SavedCall *x = g_new0(SavedCall, 1);
  x->request = request;
  x->owner = g_strdup(v->owner);
  x->read_list = read_list;
  GTask *task = g_task_new(v->dialog, NULL, saved_done, NULL);
  g_task_set_task_data(task, x, saved_call_free);
  g_task_run_in_thread(task, saved_worker);
  g_object_unref(task);
}

static void saved_open(char *intent) {
  if (APP->saved_dialog || APP->switching || APP->login_busy) { g_free(intent); return; }
  char *owner = DZOfflineListenerKey();
  if (!owner || !*owner) {
    if (owner) DZFree(owner);
    g_free(intent);
    toast(APP, _("Sign in to access saved lists"));
    return;
  }
  SavedView *v = g_new0(SavedView, 1);
  v->owner = g_strdup(owner);
  DZFree(owner);
  v->cold = DZOfflineMode() == 1;
  v->intent = intent;
  v->dialog = adw_dialog_new();
  g_set_weak_pointer(&APP->saved_dialog, v->dialog);
  g_object_set_data_full(G_OBJECT(v->dialog), "saved", v, saved_free);
  g_signal_connect(v->dialog, "closed", G_CALLBACK(saved_closed), v);
  adw_dialog_set_title(v->dialog, _("Offline collections"));
  adw_dialog_set_content_width(v->dialog, 480);
  adw_dialog_set_content_height(v->dialog, 570);
  AdwToolbarView *tv = ADW_TOOLBAR_VIEW(adw_toolbar_view_new());
  adw_toolbar_view_add_top_bar(tv, adw_header_bar_new());
  GtkWidget *scroll = gtk_scrolled_window_new();
  gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
  GtkBox *box = GTK_BOX(gtk_box_new(GTK_ORIENTATION_VERTICAL, 12));
  gtk_widget_set_margin_start(GTK_WIDGET(box), 16);
  gtk_widget_set_margin_end(GTK_WIDGET(box), 16);
  gtk_widget_set_margin_top(GTK_WIDGET(box), 12);
  gtk_widget_set_margin_bottom(GTK_WIDGET(box), 18);
  v->status = GTK_LABEL(impex_label(_("Loading…"), FALSE, FALSE));
  v->bar = GTK_PROGRESS_BAR(gtk_progress_bar_new());
  gtk_widget_set_visible(GTK_WIDGET(v->bar), FALSE);
  v->actions = GTK_BOX(gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8));
  v->lists = GTK_BOX(gtk_box_new(GTK_ORIENTATION_VERTICAL, 12));
  v->notice = impex_label(_("Saved songs or playback changed. Check the list and select a song again."), FALSE, FALSE);
  gtk_widget_set_visible(v->notice, FALSE);
  gtk_box_append(box, v->notice);
  gtk_box_append(box, GTK_WIDGET(v->status));
  gtk_box_append(box, GTK_WIDGET(v->bar));
  gtk_box_append(box, GTK_WIDGET(v->actions));
  gtk_box_append(box, GTK_WIDGET(v->lists));
  gtk_scrolled_window_set_child(GTK_SCROLLED_WINDOW(scroll), GTK_WIDGET(box));
  adw_toolbar_view_set_content(tv, scroll);
  adw_dialog_set_child(v->dialog, GTK_WIDGET(tv));
  dialog_present(v->dialog, GTK_WIDGET(APP->win));
  saved_send(v, saved_request("status", NULL, NULL), TRUE);
}

/* The header button of a track list. */
static void saved_current(GtkButton *button, gpointer list) {
  (void)button;
  App *a = APP;
  ListPage *l = list;
  const char *kind = l->kind == LOAD_ALBUM ? "album" :
                     l->kind == LOAD_PLAYLIST ? "playlist" :
                     l->kind == LOAD_FAVORITES ? "liked" : NULL;
  if (!kind || a->switching || a->login_busy || !a->premium) return;
  g_autoptr(JsonObject) source = json_object_new();
  json_object_set_string_member(source, "kind", kind);
  if (l->kind != LOAD_FAVORITES) {
    if (!*l->id) return;
    json_object_set_string_member(source, "id", l->id);
  }
  json_object_set_string_member(source, "title", list_title(l));
  saved_open(saved_request("prepare", source, NULL));
}

static void saved_library(GtkButton *button, gpointer data) {
  (void)button; (void)data;
  saved_open(NULL);
}

static void saved_menu(GSimpleAction *action, GVariant *param, gpointer data) {
  (void)action; (void)param; (void)data;
  saved_open(NULL);
}
