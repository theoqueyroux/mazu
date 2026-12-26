#!/usr/bin/env bash
# The half of scripts/e2e.sh that runs inside the VM, as the user who installs the product.
# Usage: PRODUCT=<name> guest.sh <function> [arguments]
set -euo pipefail

# Some systems hide new files from other users, and Jellyfin runs as one.
umask 0027

export XDG_RUNTIME_DIR=/run/user/$UID
export DOCKER_HOST=unix://$XDG_RUNTIME_DIR/docker.sock

media=/mnt/media/$PRODUCT
units=$HOME/.config/systemd/user
data=$HOME/.local/share/$PRODUCT
fixture=http://198.51.100.1:8000
idle_seconds=20

# The login that the tests end up with; the other one belongs to the change that gets killed.
username=final-user password=final-password-2
interrupted_username=interrupted-user interrupted_password=interrupted-password-1

declare -A ports=(
  [prowlarr]=9696 [qbittorrent]=8080 [sonarr]=8989 [radarr]=7878 [bazarr]=6767 [jellyfin]=8096
)
declare -A keys=()

fail() {
  printf 'e2e: %s\n' "$*" >&2
  exit 1
}

wait_until() {
  local seconds=$1 goal=$2 start=$SECONDS
  local deadline=$((start + seconds))
  shift 2
  until "$@"; do
    ((SECONDS < deadline)) || fail "not within $seconds seconds: $goal"
    sleep 0.5
  done
  printf '%4d s: %s\n' $((SECONDS - start)) "$goal"
}

product() { "$HOME/.local/bin/$PRODUCT" "$@"; }

url() { printf 'http://127.0.0.1:%d%s' "${ports[$1]}" "${2:-}"; }

is_active() { systemctl --user --quiet is-active "$1"; }

# --- Logins ---

jellyfin_login() {
  curl -sS --fail-with-body --json "$(jq -n --arg u "$1" --arg p "$2" '{Username: $u, Pw: $p}')" \
    -H 'Authorization: MediaBrowser Client="e2e", Device="e2e", DeviceId="e2e", Version="1"' \
    "$3/Users/AuthenticateByName"
}

# Succeeds only when the web page of the service takes the login.
accepts() {
  local service=$1 form=(--data-urlencode "username=$2" --data-urlencode "password=$3") answer
  local status=(curl -sS -o /dev/null -w '%{http_code} %{redirect_url}')
  case $service in
    jellyfin) jellyfin_login "$2" "$3" "$(url jellyfin)" > /dev/null 2>&1 ;;
    qbittorrent)
      answer=$("${status[@]}" "${form[@]}" "$(url qbittorrent /api/v2/auth/login)")
      [[ $answer == 204* ]]
      ;;
    bazarr)
      answer=$("${status[@]}" -d action=login "${form[@]}" "$(url bazarr /api/system/account)")
      [[ $answer == 204* ]]
      ;;
    *)
      answer=$("${status[@]}" "${form[@]}" "$(url "$service" /login)")
      [[ $answer == 302* && $answer != *loginFailed* ]]
      ;;
  esac
}

every_service_accepts_login() {
  local service
  for service in "${!ports[@]}"; do
    accepts "$service" "$username" "$password" || fail "$service refuses the login"
  done
}

# Logs in like a browser, which gets the API key from the page and never shows it.
open_page() {
  local jar
  jar=$(mktemp)
  curl -sS --fail -o /dev/null -c "$jar" --data-urlencode "username=$username" \
    --data-urlencode "password=$password" "$(url "$1" /login)"
  keys[$1]=$(curl -sS --fail -b "$jar" "$(url "$1" /initialize.json)" | jq -er .apiKey)
  rm "$jar"
}

api() {
  local service=$1 method=$2 path=$3
  curl -sS --fail-with-body -X "$method" -H "X-Api-Key: ${keys[$service]}" \
    ${4:+--json "$4"} "$(url "$service" "$path")"
}

# --- Install and login ---

install() {
  "./$PRODUCT" install --media "$media"
  shorten_idle_time
}

shorten_idle_time() {
  local service unit command
  for service in "${!ports[@]}"; do
    unit=$PRODUCT-$service-proxy.service
    command=$(grep '^ExecStart=.*--exit-idle-time=5min' "$units/$unit")
    printf '[Service]\nExecStart=\n%s\n' "${command/=5min/=${idle_seconds}s}" \
      | systemctl --user edit --stdin --drop-in=e2e "$unit"
  done
}

# Answers the questions of --login on a terminal, which `script` provides. mazu drops what is typed
# before a question shows.
install_with_login() {
  local shown
  shown=$(mktemp)
  {
    answer "$shown" 'name for your login' "$1"
    answer "$shown" 'at least 6 characters' "$2"
    answer "$shown" 'the same again' "$2"
  } | script --quiet --return --command "$HOME/.local/bin/$PRODUCT install --login" /dev/null \
    | tee "$shown"
}

answer() {
  wait_until 60 "asked for the $2" grep -q "$2" "$1" >&2
  printf '%s\n' "$3"
}

interrupt_login() {
  local generated direct=http://127.0.0.1:18096
  generated=$(< "$data/password")
  install_with_login "$interrupted_username" "$interrupted_password" &
  # Jellyfin changes first and Bazarr last.
  wait_until 60 'Jellyfin takes the new login' eval \
    "jellyfin_login $interrupted_username $interrupted_password $direct > /dev/null 2>&1"
  pkill -KILL -u "$UID" -f "bin/$PRODUCT install"
  wait || true
  ! accepts bazarr "$interrupted_username" "$interrupted_password" \
    || fail 'the install was killed too late: every service has the new login'

  install_with_login "$username" "$password"
  every_service_accepts_login
  local service
  for service in "${!ports[@]}"; do
    ! accepts "$service" "$interrupted_username" "$interrupted_password" \
      || fail "$service still takes the interrupted login"
    ! accepts "$service" "$PRODUCT" "$generated" || fail "$service still takes the first login"
  done
}

# --- Requests, downloads and imports ---

add_indexer() {
  local indexer
  open_page prowlarr
  open_page radarr
  open_page sonarr
  indexer=$(api prowlarr GET /api/v1/indexer/schema | jq --arg url "$fixture" '
    map(select(.name == "Generic Torznab"))[0]
    | .name = "Fixture" | .enable = true | .appProfileId = 1
    | (.fields[] | select(.name == "baseUrl")).value = $url')
  api prowlarr POST /api/v1/indexer "$indexer" > /dev/null
  wait_until 60 'Radarr knows the indexer' has_indexer radarr
  wait_until 60 'Sonarr knows the indexer' has_indexer sonarr
}

has_indexer() { api "$1" GET /api/v3/indexer | jq -e 'length == 1' > /dev/null; }

# request <service> <resource> <search term> <fields to add>
request() {
  local service=$1 titles=/api/v3/$2 term=$3 fields=$4 title profile root
  open_page "$service"
  profile=$(api "$service" GET /api/v3/qualityprofile \
    | jq -e '.[] | select(.name == "HD-1080p").id')
  root=$(api "$service" GET /api/v3/rootfolder | jq -e '.[0].path')
  title=$(api "$service" GET "$titles/lookup?term=$term" | jq -e "
    .[0] + {qualityProfileId: $profile, rootFolderPath: $root, monitored: true} + $fields")
  api "$service" POST "$titles" "$title" > /dev/null
}

library_video() { find "$media/library/$1" -name '*.mkv' | grep .; }

wait_for_import() {
  wait_until 180 "an import into $1" eval "library_video $1 > /dev/null"
}

# The subtitle sites in the VM have a certificate that Bazarr rejects by default.
accept_test_certificate() {
  keys[bazarr]=$(jq -er .APIKeys.bazarr "$data/config.json")
  curl -sS --fail -H "X-Api-Key: ${keys[bazarr]}" "$(url bazarr /api/system/settings)" \
    --data-urlencode settings-general-disable_all_providers_ssl_verify=true
}

film() {
  product seed on
  accept_test_certificate
  add_indexer
  request radarr movie tmdb:10331 '{addOptions: {searchForMovie: true}}'
  wait_for_import movies
  check_import movies radarr
  check_playback
  wait_until 240 'an English subtitle is next to the film' has_english_subtitle
}

# The download itself only has a French one.
has_english_subtitle() {
  local video
  video=$(library_video movies)
  grep -qs 'found subtitle' "${video%.mkv}.en.srt"
}

check_import() {
  local library=$media/library/$1 downloads=$media/downloads/$2 video wrong
  video=$(library_video "$1")
  [[ -n $(find "$downloads" -samefile "$video") ]] || fail "$video is not a hardlink"
  wrong=$(find "$media" ! -user "$USER")
  [[ -z $wrong ]] || fail "files of another user: $wrong"
  [[ -n $(find "$downloads" -name '*.exe') ]] || fail 'the download has no .exe to refuse'
  wrong=$(find "$library" -type f ! -name '*.mkv' ! -name '*.srt' ! -name ".$PRODUCT")
  [[ -z $wrong ]] || fail "imported by mistake: $wrong"
}

# Nobody asks for the film, so only the seeding keeps qBittorrent up. Without it, the download goes
# and the video stays.
seeding() {
  local video before
  video=$(library_video movies)
  before=$(sha256sum "$video")
  sleep $((3 * idle_seconds))
  is_active "$PRODUCT-qbittorrent.service" || fail 'qBittorrent stopped although seeding is on'
  [[ -n $(find "$media/downloads" -samefile "$video") ]] || fail 'the shared download is gone'
  product seed off
  wait_until 120 'the imported download is removed' download_is_gone radarr
  sha256sum --check --quiet <<< "$before" || fail 'the video of the library changed'
}

download_is_gone() { [[ -z $(find "$media/downloads/$1" -type f ! -name ".$PRODUCT") ]]; }

check_playback() {
  local token item
  token=$(jellyfin_login "$username" "$password" "$(url jellyfin)" | jq -er .AccessToken)
  wait_until 120 'Jellyfin lists the film' eval "film_id $token > /dev/null"
  item=$(film_id "$token")
  curl -sS --fail -H "Authorization: MediaBrowser Token=\"$token\"" \
    "$(url jellyfin "/Videos/$item/stream?static=true")" | cmp - "$(library_video movies)"
}

film_id() {
  curl -sS --fail -H "Authorization: MediaBrowser Token=\"$1\"" \
    "$(url jellyfin '/Items?Recursive=true&IncludeItemTypes=Movie')" | jq -er '.Items[0].Id'
}

# --- Idle shutdown ---

asleep() {
  product status | awk 'NR > 1 && $2 != "asleep" { exit 1 }' && ! is_active docker.service
}

wait_for_sleep() { wait_until 180 'every service and the Docker daemon stop' asleep; }

limit_downloads() { curl -sS --fail -X PUT "$fixture/limit/$1"; }

stay_awake() {
  limit_downloads 500000
  request sonarr series tvdb:71471 \
    '{addOptions: {monitor: "pilot", searchForMissingEpisodes: true}}'
  wait_until 60 'the download starts' downloading
  # From here on nothing connects to a service until the download is over.
  wait_until $((3 * idle_seconds)) 'the proxies stop' proxies_stopped
  local end=$((SECONDS + 3 * idle_seconds)) unit
  while ((SECONDS < end)); do
    for unit in docker "$PRODUCT-qbittorrent" "$PRODUCT-sonarr"; do
      is_active "$unit.service" || fail "$unit stopped during a download"
    done
    sleep 1
  done
  downloading || fail 'the download ended too early to prove anything'
  proxies_stopped || fail 'a connection kept the services up'
  limit_downloads 0
  wait_for_import series
  wait_until 120 'the imported download is removed' download_is_gone sonarr
  library_video series > /dev/null || fail 'the video went with its download'
}

# An unfinished download lives in the incomplete folder, so this needs no connection.
downloading() { [[ -n $(find "$media/downloads/incomplete" -name '*.mkv*' -size +0) ]]; }

# The gate of FlareSolverr does not count: Prowlarr keeps it up for about two minutes after its last
# request, and it holds neither Sonarr nor qBittorrent.
proxies_stopped() {
  local unit
  for unit in "$units/$PRODUCT"-*-proxy.service; do
    [[ $unit == *-flaresolverr-* ]] || ! is_active "${unit##*/}" || return
  done
}

# --- Update ---

# Lets only Radarr have a new version, which loses its database and then does not start.
break_new_version() {
  cat << EOF
#!/usr/bin/env bash
if [[ \$1 == pull && \$* != */radarr:* ]]; then
  exit 1
fi
"$(command -v docker)" "\$@" || exit
if [[ " \$* " == *' up '*' radarr '* ]] && ! grep -q 'radarr:$1@' '$data/images.json'; then
  "$(command -v docker)" exec $PRODUCT-radarr-1 sh -c 'rm /config/*.db'
  exit 1
fi
EOF
}

failed_update() {
  local old=7.0.0.1 programs output
  programs=$(mktemp -d)
  open_page radarr
  api radarr POST /api/v3/tag '{"label": "kept"}' > /dev/null
  # The same image under a lower version, so that there always is an update.
  sed -Ei "s|(/radarr):[^@]+@|\1:$old@|" "$data/images.json"
  break_new_version "$old" > "$programs/docker"
  chmod +x "$programs/docker"
  if output=$(PATH=$programs:$PATH product update-services 2>&1); then
    fail "the update did not fail: $output"
  fi
  printf '%s\n' "$output"
  # Without this, an update that never began would pass too.
  grep -q 'radarr .* did not start; the old version runs again' <<< "$output" \
    || fail 'Radarr did not return to its old version'
  grep -q "/radarr:$old@" "$data/images.json" || fail 'Radarr keeps the new version'
  [[ ! -e $data/update.json ]] || fail 'the update is still pending'
  open_page radarr
  api radarr GET /api/v3/tag | jq -e 'any(.label == "kept")' > /dev/null \
    || fail 'the settings of Radarr are not back'
}

# --- Media disk ---

media_services() { printf '%s\n' "${!ports[@]}" | grep -vx prowlarr; }

refuses_connections() {
  local code=0
  curl -sS -o /dev/null "$(url "$1")" 2> /dev/null || code=$?
  ((code == 7)) # Nothing listens.
}

services_without_media_are_off() {
  local service
  for service in $(media_services); do
    wait_until 30 "$service refuses connections" refuses_connections "$service"
  done
  accepts prowlarr "$username" "$password" || fail 'Prowlarr needs no media but does not work'
}

services_return() {
  local service
  for service in $(media_services); do
    wait_until 30 "$service listens" is_active "$PRODUCT-$service.socket"
  done
  every_service_accepts_login
}

# --- Uninstall ---

# The marker files are mazu's own, and removing them changes the directories they are in.
media_state() {
  cd "$media"
  find . -type f ! -name ".$PRODUCT" -printf '%p %m %u %g %s %n %T@\n' | sort
  find . -type f ! -name ".$PRODUCT" -print0 | sort -z | xargs -0 sha256sum
}

uninstall() {
  local before after
  before=$(media_state)
  [[ $(grep -c '\.mkv$' <<< "$before") -ge 2 ]] || fail 'the media folder has no videos to keep'
  ! product uninstall <<< no || fail 'uninstall went on without a yes'
  every_service_accepts_login
  product uninstall <<< yes
  after=$(media_state)
  diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") || fail 'uninstall changed the media'
  check_nothing_left
}

# Reinstalls next to the kept videos. Only what is in mazu's two directories may go.
uninstall_all() {
  local outside=$HOME/outside
  mkdir -p "$outside" "$media/mine"
  echo keep | tee "$outside/file" "$media/mine/file" > "$media/file"
  install
  ln -s "$outside" "$media/library/movies/link"
  ln "$media/mine/file" "$media/library/movies/hardlink"
  ! product uninstall --all <<< yes || fail 'a plain yes deleted the videos'
  library_video movies > /dev/null || fail 'the videos are gone without the right answer'
  product uninstall --all <<< 'delete videos'
  [[ ! -e $media/library && ! -e $media/downloads ]] || fail 'videos are left'
  [[ $(cat "$outside/file" "$media/mine/file" "$media/file") == $'keep\nkeep\nkeep' ]] \
    || fail 'something else was deleted'
  check_nothing_left
}

docker_stopped() { ! is_active docker.service; }

check_nothing_left() {
  local left
  left=$(find "$units" -name "$PRODUCT-*" ! -type d
    systemctl --user list-units --all --plain --no-legend "$PRODUCT-*")
  [[ -z $left ]] || fail "units left: $left"
  [[ ! -e $HOME/.config/cdi/$PRODUCT.json ]] || fail 'the CDI file is left'
  [[ ! -e $HOME/.local/bin/$PRODUCT ]] || fail 'the program is left'
  wait_until 30 'the Docker daemon stops' docker_stopped
  systemctl --user start docker.service
  left=$(docker ps --all --quiet --filter "label=com.docker.compose.project=$PRODUCT")
  [[ -z $left ]] || fail "containers left: $left"
  left=$(docker volume ls --quiet --filter "name=^${PRODUCT}_"; docker image ls --quiet)
  [[ -z $left ]] || fail "Docker data left: $left"
  [[ ! -e $data ]] || fail "the data directory is left"
}

"$@"
