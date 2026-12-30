/* Podcasts: the section (the shows the listener follows, their latest episodes and a
 * search) and a page for each show. All of them read the same local shelf for follows
 * and progress. A job owns all of its input. Only the GTK thread touches a page. */
typedef struct _PodPage {
  AdwNavigationPage *page;  /* of a show; NULL for the section, which stays */
  GtkWidget *box;           /* rebuilt by pod_render */
  GtkWidget *entry, *tabs[2]; /* the section: search, My podcasts, Latest episodes */
  GtkWidget *list;          /* the episodes on it, updated in place */
  GtkWidget *follow;        /* the button of a show */
  char *query, *show, *name, *art;
  JsonArray *items;         /* what it lists, NULL until it is there */
  gboolean latest, loading, saving;
  gint64 missing;           /* shows without an answer in the latest episodes */
  guint gen;                /* drops the answer to an earlier request */
  guint drawn;              /* drops covers for rows that are gone */
} PodPage;

typedef struct {
  PodPage *pod;
  AdwNavigationPage *page; /* our ref: Back may have dropped it meanwhile */
  char *owner, *query, *show, *edit;
  char *library, *answer;
  guint gen;
  gboolean latest, cached; /* cached = only reread local markers for the existing page */
} PodJob;

static void pod_job_free(gpointer data) {
  PodJob *j = data;
  g_free(j->owner); g_free(j->query); g_free(j->show); g_free(j->edit);
  g_free(j->library); g_free(j->answer);
  g_clear_object(&j->page);
  g_free(j);
}

static void pod_clear(PodPage *p) {
  g_clear_pointer(&p->query, g_free);
  g_clear_pointer(&p->show, g_free);
  g_clear_pointer(&p->name, g_free);
  g_clear_pointer(&p->art, g_free);
  g_clear_pointer(&p->items, json_array_unref);
  p->latest = FALSE;
  p->missing = 0;
}

static void pod_page_free(gpointer data) {
  pod_clear(data);
  g_free(data);
}

static void pod_done(GObject *src, GAsyncResult *res, gpointer data);

static void pod_worker(GTask *task, gpointer src, gpointer data, GCancellable *c) {
  (void)src; (void)c;
  PodJob *j = data;
  char *raw = DZPodcastLibraryJSON(j->owner, j->edit ? j->edit :
                                  j->latest ? "{\"action\":\"feed\"}" : "{\"action\":\"library\"}");
  j->library = g_strdup(raw);
  if (raw) DZFree(raw);
  if (!j->cached && (j->show || j->query)) {
    raw = j->show ? DZPodcastEpisodesJSON(j->show) : DZSearchPodcastsJSON(j->query);
    j->answer = g_strdup(raw);
    if (raw) DZFree(raw);
  }
  g_task_return_boolean(task, TRUE);
}

static void pod_request(PodPage *p, const char *edit, gboolean cached) {
  if (cached && !edit && p->saving) return; /* the answer to the change has the markers, too */
  p->gen++;
  if (!cached) {
    p->missing = 0;
    g_clear_pointer(&p->items, json_array_unref);
    p->list = p->follow = NULL;
    p->drawn++;
    box_status(p->box, p->show || p->latest ? _("Loading episodes…") :
                       p->query ? _("Searching…") : _("Loading…"));
  }
  /* Another tab can overtake a local write. pod_done starts the requested
   * page after the save, without reissuing the edit. */
  if (filter_switching || p->saving) return;
  PodJob *j = g_new0(PodJob, 1);
  j->pod = p;
  j->page = p->page ? g_object_ref(p->page) : NULL;
  j->gen = p->gen;
  j->owner = g_strdup(APP->listener_key);
  j->query = g_strdup(p->query);
  j->show = g_strdup(p->show);
  j->cached = cached;
  j->latest = p->latest && !cached;
  j->edit = g_strdup(edit);
  if (edit) p->saving = TRUE;
  if (!cached) p->loading = TRUE;
  GTask *task = g_task_new(NULL, NULL, pod_done, NULL);
  task_for_listener(task);
  g_task_set_task_data(task, j, pod_job_free);
  g_task_run_in_thread(task, pod_worker);
  g_object_unref(task);
}

static void pod_load(PodPage *p) { pod_request(p, NULL, FALSE); }
static void pod_refresh(GtkButton *b, gpointer data) { (void)b; pod_load(data); }
/* What is on the page stays; a page without its content asks for all of it. */
static void pod_reread(PodPage *p) {
  if (!p->loading) pod_request(p, NULL, p->items != NULL);
}

/* A follow, a marker or the saved position changed: show it on every page. */
static void pods_refresh(App *a, PodPage *except) {
  if (a->pods != except &&
      (a->pods->items || !g_strcmp0(gtk_stack_get_visible_child_name(a->content_stack), "podcasts")))
    pod_reread(a->pods);
  for (AdwNavigationPage *page = adw_navigation_view_get_visible_page(a->nav); page;
       page = adw_navigation_view_get_previous_page(a->nav, page)) {
    PodPage *p = g_object_get_data(G_OBJECT(page), "podcast");
    if (p && p != except) pod_reread(p);
  }
}

static void pod_tabs_update(PodPage *p) { /* none while searching */
  set_toggled(GTK_BUTTON(p->tabs[0]), !p->query && !p->latest);
  set_toggled(GTK_BUTTON(p->tabs[1]), p->latest);
}

/* The section belongs to the listener. Their pages of shows are closed with the others. */
static void pods_forget(App *a) {
  PodPage *p = a->pods;
  p->gen++;
  p->drawn++;
  p->loading = FALSE;
  p->list = NULL;
  pod_clear(p);
  box_clear(p->box);
  gtk_editable_set_text(GTK_EDITABLE(p->entry), "");
  pod_tabs_update(p);
}

/* My podcasts, the latest episodes, or (with a query) a search */
static void pod_section(PodPage *p, const char *query, gboolean latest) {
  char *kept = g_strdup(query);
  pod_clear(p);
  p->query = kept;
  p->latest = latest;
  if (!query) gtk_editable_set_text(GTK_EDITABLE(p->entry), "");
  pod_tabs_update(p);
  pod_load(p);
}
static void on_pod_home(GtkButton *b, gpointer data) { (void)b; pod_section(data, NULL, FALSE); }
static void on_pod_feed(GtkButton *b, gpointer data) { (void)b; pod_section(data, NULL, TRUE); }
static void on_pod_search_activate(GtkText *text, gpointer data) {
  g_autofree char *q = g_strstrip(g_strdup(gtk_editable_get_text(GTK_EDITABLE(text))));
  if (*q) pod_section(data, q, FALSE);
}

static void on_pod_show_activated(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
  (void)box;
  if (!row) return;
  open_show(data, g_object_get_data(G_OBJECT(row), "podcast_id"),
            g_object_get_data(G_OBJECT(row), "podcast_name"),
            g_object_get_data(G_OBJECT(row), "podcast_art"));
}

static void on_pod_episode_activated(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
  (void)box;
  if (!row || filter_switching) return;
  JsonObject *ep = g_object_get_data(G_OBJECT(row), "pod-item");
  g_autofree char *id = jstr(ep, "id"), *title = jstr(ep, "title"), *art = jstr(ep, "artworkUrl");
  play_episode(data, id, title, art, jint(ep, "durationMs"));
}

/* The engine writes the progress of this episode, so its marker has to wait. */
static gboolean pod_active(App *a, const char *id) {
  if (!id || !a->playing_episode || a->episode_start_failed || g_strcmp0(id, a->episode_id)) return FALSE;
  int state = DZState();
  return a->pending_starts || state == 1 || state == 2 || state == 3;
}

/* From the tick: another episode plays, or the engine has saved how far one got. */
static void pods_follow_player(App *a) {
  const char *active = pod_active(a, a->episode_id) ? a->episode_id : NULL;
  long long version = DZPodcastProgressVersion();
  if (!g_strcmp0(active, a->pod_active) && version == a->pod_progress) return;
  g_free(a->pod_active);
  a->pod_active = g_strdup(active);
  a->pod_progress = version;
  pods_refresh(a, NULL);
}

static void on_pod_edit(GtkButton *b, gpointer data) {
  PodPage *p = data;
  const char *episode = g_object_get_data(G_OBJECT(b), "pod-marker");
  const char *edit = g_object_get_data(G_OBJECT(b), "pod-edit");
  if (!edit || p->saving || filter_switching || (episode && pod_active(APP, episode))) return;
  pod_request(p, edit, TRUE);
}

static void pod_bind_edit(PodPage *p, GtkWidget *b, const char *action, const char *episode) {
  g_autoptr(JsonNode) root = json_node_new(JSON_NODE_OBJECT);
  JsonObject *o = json_object_new();
  json_node_take_object(root, o);
  json_object_set_string_member(o, "action", action);
  if (episode) {
    json_object_set_string_member(o, "id", episode);
    g_object_set_data_full(G_OBJECT(b), "pod-marker", g_strdup(episode), g_free);
  } else {
    JsonObject *show = json_object_new();
    json_object_set_string_member(show, "id", p->show);
    json_object_set_string_member(show, "name", p->name);
    json_object_set_string_member(show, "artworkUrl", p->art ? p->art : "");
    json_object_set_object_member(o, "show", show);
  }
  g_object_set_data_full(G_OBJECT(b), "pod-edit", json_to_string(root, FALSE), g_free);
}

static GtkWidget *pod_button(const char *label, GCallback cb, PodPage *p, gboolean toggle) {
  GtkWidget *b = g_object_new(GTK_TYPE_BUTTON, "label", label, "accessible-role",
                              toggle ? GTK_ACCESSIBLE_ROLE_TOGGLE_BUTTON : GTK_ACCESSIBLE_ROLE_BUTTON, NULL);
  GtkLabel *text = GTK_LABEL(gtk_button_get_child(GTK_BUTTON(b)));
  gtk_label_set_wrap(text, TRUE);
  gtk_label_set_wrap_mode(text, PANGO_WRAP_WORD_CHAR);
  gtk_label_set_justify(text, GTK_JUSTIFY_CENTER);
  gtk_widget_set_valign(b, GTK_ALIGN_CENTER);
  g_signal_connect(b, "clicked", cb, p);
  return b;
}

static void pod_message(PodPage *p, const char *message) {
  GtkWidget *label = gtk_label_new(message);
  gtk_label_set_wrap(GTK_LABEL(label), TRUE);
  gtk_label_set_justify(GTK_LABEL(label), GTK_JUSTIFY_CENTER);
  gtk_widget_add_css_class(label, "dim-label");
  gtk_widget_set_margin_top(label, 12);
  gtk_box_append(GTK_BOX(p->box), label);
}

/* Follow or Unfollow, once the name that is saved with the show is known. */
static void pod_show_update(PodPage *p, JsonArray *shows) {
  gboolean following = FALSE;
  for (guint i = 0; i < json_array_get_length(shows) && !following; i++) {
    JsonObject *show = json_array_get_object_element(shows, i);
    if (g_strcmp0(form_string(show, "id"), p->show)) continue;
    following = TRUE;
    if (!p->name) p->name = jstr(show, "name");
    if (!p->art) p->art = jstr(show, "artworkUrl");
  }
  if (json_array_get_length(p->items)) { /* opened from a link */
    JsonObject *ep = json_array_get_object_element(p->items, 0);
    if (!p->name || !*p->name) { g_free(p->name); p->name = jstr(ep, "podcastName"); }
    if (!p->art || !*p->art) { g_free(p->art); p->art = jstr(ep, "artworkUrl"); }
  }
  if (!p->name || !*p->name) return;
  adw_navigation_page_set_title(p->page, p->name);
  gtk_button_set_label(GTK_BUTTON(p->follow), following ? _("Unfollow") : _("Follow"));
  pod_bind_edit(p, p->follow, following ? "unfollow" : "follow", NULL);
  gtk_widget_set_visible(p->follow, TRUE);
}

/* What changes on the row of an episode while the page is open. */
static void pod_episode_update(PodPage *p, GtkWidget *row, JsonObject *states) {
  JsonObject *ep = g_object_get_data(G_OBJECT(row), "pod-item");
  GtkWidget *marker = g_object_get_data(G_OBJECT(row), "marker");
  const char *id = form_string(ep, "id");
  JsonObject *progress = form_object(states, id);
  gboolean played = jbool(progress, "played");
  gint64 pos = jint(progress, "positionMs"), dur = jint(ep, "durationMs");
  g_autofree char *date = jstr(ep, "releaseDate");
  g_autofree char *show = jstr(ep, "podcastName");
  g_autoptr(GString) sub = g_string_new(p->latest ? show : "");
  if (*date) g_string_append_printf(sub, "%s%s", sub->len ? " · " : "", date);
  if (dur > 0) {
    g_autofree char *length = ms_to_text(dur);
    g_string_append_printf(sub, "%s%s", sub->len ? " · " : "", length);
  }
  if (played) g_string_append_printf(sub, "%s%s", sub->len ? " · " : "", _("Played"));
  else if (pos > 0 && (dur <= 0 || pos < dur)) {
    g_autofree char *time = ms_to_text(pos);
    g_autofree char *resume = g_strdup_printf(_("Resume at %s"), time);
    g_string_append_printf(sub, "%s%s", sub->len ? " · " : "", resume);
  }
  adw_action_row_set_subtitle(ADW_ACTION_ROW(row), sub->str);
  gtk_button_set_icon_name(GTK_BUTTON(marker), played ? "object-select-symbolic" : "checkbox-symbolic");
  set_hint(marker, played ? _("Mark as unplayed") : _("Mark as played"));
  gtk_widget_set_sensitive(marker, !pod_active(APP, id));
  pod_bind_edit(p, marker, played ? "unplayed" : "played", id);
}

static GtkWidget *pod_episode_row(PodPage *p, JsonObject *ep) {
  g_autofree char *id = jstr(ep, "id"), *title = jstr(ep, "title"), *art = jstr(ep, "artworkUrl");
  GtkWidget *row = adw_action_row_new();
  gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(row), TRUE);
  adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(row), FALSE);
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), title);
  adw_action_row_set_title_lines(ADW_ACTION_ROW(row), 2);
  g_object_set_data_full(G_OBJECT(row), "pod-item", json_object_ref(ep), (GDestroyNotify)json_object_unref);
  if (p->latest) { /* episodes of several shows */
    GtkWidget *cov = thumb_new(44, FALSE);
    fetch_picture(GTK_PICTURE(cov), art, &p->drawn, p->drawn);
    adw_action_row_add_prefix(ADW_ACTION_ROW(row), cov);
  }
  add_copy_suffix(row, "episode", id);
  GtkWidget *marker = gtk_button_new();
  gtk_widget_add_css_class(marker, "flat");
  gtk_widget_set_valign(marker, GTK_ALIGN_CENTER);
  g_signal_connect(marker, "clicked", G_CALLBACK(on_pod_edit), p);
  adw_action_row_add_suffix(ADW_ACTION_ROW(row), marker);
  g_object_set_data(G_OBJECT(row), "marker", marker);
  GtkWidget *play = gtk_image_new_from_icon_name("media-playback-start-symbolic");
  gtk_widget_add_css_class(play, "dim-label");
  adw_action_row_add_suffix(ADW_ACTION_ROW(row), play);
  return row;
}

static void pod_render(PodPage *p, JsonArray *shows, JsonObject *states) {
  gboolean episodes = p->show || p->latest;
  guint n = p->items ? json_array_get_length(p->items) : 0;
  p->list = p->follow = NULL;
  p->drawn++;
  if (!p->items) {
    box_failed(p->box, _("Couldn’t update podcasts"), G_CALLBACK(pod_refresh), p);
    return;
  }
  if (!n && !p->show && !p->missing) {
    box_status(p->box, !p->query && !json_array_get_length(shows) ? _("Search for a podcast to get started") :
                       episodes ? _("No episodes") : _("No shows found"));
    return;
  }
  box_clear(p->box);
  if (p->show) {
    p->follow = pod_button("", G_CALLBACK(on_pod_edit), p, FALSE);
    gtk_widget_set_halign(p->follow, GTK_ALIGN_START);
    gtk_widget_set_visible(p->follow, FALSE);
    gtk_box_append(GTK_BOX(p->box), p->follow);
    pod_show_update(p, shows);
  }
  if (p->missing > 0) pod_message(p, _("Some shows couldn’t load. Refresh to try again."));
  if (!n) {
    if (p->show) pod_message(p, _("No episodes"));
    return;
  }
  GtkWidget *list = artist_listbox(episodes ? G_CALLBACK(on_pod_episode_activated)
                                            : G_CALLBACK(on_pod_show_activated), APP);
  for (guint i = 0; i < n; i++) {
    JsonObject *item = json_array_get_object_element(p->items, i);
    const char *id = form_string(item, "id");
    if (!id || !*id) continue;
    GtkWidget *row = episodes ? pod_episode_row(p, item) : show_row(item, &p->drawn, p->drawn);
    if (episodes) pod_episode_update(p, row, states);
    gtk_list_box_append(GTK_LIST_BOX(list), row);
  }
  gtk_box_append(GTK_BOX(p->box), list);
  if (episodes) p->list = list;
}

/* The rows stay, and with them the keyboard focus and the scroll position. */
static void pod_update(PodPage *p, JsonArray *shows, JsonObject *states) {
  if (p->follow) pod_show_update(p, shows);
  for (GtkWidget *row = p->list ? gtk_widget_get_first_child(p->list) : NULL; row;
       row = gtk_widget_get_next_sibling(row))
    pod_episode_update(p, row, states);
}

static gboolean pod_same_shows(JsonArray *a, JsonArray *b) {
  guint n = json_array_get_length(a);
  if (n != json_array_get_length(b)) return FALSE;
  for (guint i = 0; i < n; i++)
    if (!json_node_equal(json_array_get_element(a, i), json_array_get_element(b, i))) return FALSE;
  return TRUE;
}

static void pod_done(GObject *src, GAsyncResult *res, gpointer data) {
  (void)src; (void)data;
  App *a = APP;
  PodJob *j = g_task_get_task_data(G_TASK(res));
  PodPage *p = j->pod;
  if (j->edit) p->saving = FALSE;
  if (!j->cached && j->gen == p->gen) p->loading = FALSE;
  if (filter_switching) return; /* pods_refresh follows when the switch has failed */
  if (j->edit) pods_refresh(a, p);
  if (j->gen != p->gen || task_is_stale(res) || g_strcmp0(j->owner, a->listener_key)) {
    if (j->edit) pod_reread(p);
    return;
  }
  g_autoptr(JsonNode) root = j->library ? json_from_string(j->library, NULL) : NULL;
  JsonObject *shelf = root && JSON_NODE_HOLDS_OBJECT(root) ? json_node_get_object(root) : NULL;
  JsonArray *shows = shelf_array(shelf, "shows");
  JsonObject *states = form_object(shelf, "episodes");
  gboolean ok = shows && states && !g_strcmp0(form_string(shelf, "listener"), j->owner);
  if (j->cached) {
    if (!ok) {
      if (j->edit) toast(a, _("Couldn’t update podcasts"));
    } else if (p->show || p->query || p->latest) {
      pod_update(p, shows, states);
    } else if (!pod_same_shows(p->items, shows)) {
      json_array_unref(p->items);
      p->items = json_array_ref(shows);
      pod_render(p, shows, states);
    }
    return;
  }
  if (ok) {
    g_autoptr(JsonNode) reply = j->answer ? json_from_string(j->answer, NULL) : NULL;
    JsonObject *answer = reply && JSON_NODE_HOLDS_OBJECT(reply) ? json_node_get_object(reply) : NULL;
    JsonArray *items = j->show ? shelf_array(answer, "episodes") :
                       j->query ? shelf_array(answer, "podcasts") :
                       j->latest ? shelf_array(shelf, "latest") : shows;
    if (items) p->items = json_array_ref(items);
    else if (j->latest) p->items = json_array_new(); /* left out when there is none */
    p->missing = jint(shelf, "missing");
  }
  pod_render(p, shows, states);
}

/* A show on a page of its own. */
static void open_show(App *a, const char *id, const char *name, const char *art) {
  if (!id || !*id) return;
  PodPage *p = g_new0(PodPage, 1);
  p->show = g_strdup(id);
  p->name = name && *name ? g_strdup(name) : NULL;
  p->art = art && *art ? g_strdup(art) : NULL;
  AdwHeaderBar *hb;
  p->page = content_page_new(p->name ? p->name : _("Podcast"), page_column(&p->box), &hb);
  g_object_set_data_full(G_OBJECT(p->page), "podcast", p, pod_page_free);
  add_search_button(hb);
  add_link_button(hb, "show", id);
  a->nav_gen++;
  adw_navigation_view_push(a->nav, p->page);
  pod_load(p);
}

static void show_podcasts(App *a) {
  root_show(a, "podcasts");
  pod_reread(a->pods);
}

static GtkWidget *build_podcasts_view(App *a) {
  PodPage *p = a->pods = g_new0(PodPage, 1);
  GtkWidget *outer = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
  p->entry = gtk_search_entry_new();
  g_object_set(p->entry, "placeholder-text", _("Search podcasts"), NULL);
  set_accessible_name(p->entry, _("Search podcasts"));
  GtkText *text = GTK_TEXT(gtk_editable_get_delegate(GTK_EDITABLE(p->entry)));
  g_signal_connect(text, "activate", G_CALLBACK(on_pod_search_activate), p);

  GtkWidget *tabs = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
  gtk_widget_add_css_class(tabs, "linked");
  gtk_widget_set_hexpand(tabs, TRUE);
  gtk_box_set_homogeneous(GTK_BOX(tabs), TRUE);
  p->tabs[0] = pod_button(_("My podcasts"), G_CALLBACK(on_pod_home), p, TRUE);
  p->tabs[1] = pod_button(_("Latest episodes"), G_CALLBACK(on_pod_feed), p, TRUE);
  pod_tabs_update(p);
  gtk_box_append(GTK_BOX(tabs), p->tabs[0]);
  gtk_box_append(GTK_BOX(tabs), p->tabs[1]);
  GtkWidget *reload = gtk_button_new_from_icon_name("view-refresh-symbolic");
  set_hint(reload, _("Refresh"));
  g_signal_connect(reload, "clicked", G_CALLBACK(pod_refresh), p);
  GtkWidget *line = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 6);
  gtk_box_append(GTK_BOX(line), tabs);
  gtk_box_append(GTK_BOX(line), reload);

  GtkWidget *top = gtk_box_new(GTK_ORIENTATION_VERTICAL, 8);
  gtk_box_append(GTK_BOX(top), p->entry);
  gtk_box_append(GTK_BOX(top), line);
  GtkWidget *clamp = adw_clamp_new();
  adw_clamp_set_maximum_size(ADW_CLAMP(clamp), 860);
  adw_clamp_set_child(ADW_CLAMP(clamp), top);
  gtk_widget_set_margin_top(clamp, 12);
  gtk_widget_set_margin_start(clamp, 16);
  gtk_widget_set_margin_end(clamp, 16);
  gtk_box_append(GTK_BOX(outer), clamp);
  gtk_box_append(GTK_BOX(outer), page_column(&p->box));
  return outer;
}
