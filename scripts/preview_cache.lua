-- Claim one stale resource across all server processes. Reads and Redis
-- connections never wait for the remote site. A lost lease cannot overwrite
-- a later result or recreate metadata after the last link was deleted.
local p, op, ref, owner = ARGV[1], ARGV[2], ARGV[3], ARGV[4]
local key, lock = p..'preview:'..ref, p..'preview-lock:'..ref
local call = redis.call
if op == 'claim' then
    local item, page, now = p..'i:'..ARGV[5], ARGV[6], tonumber(ARGV[7])
    if not visible(p,item) then return 'changed' end
    local link = cjson.decode(call('HGET',item,'smart_links') or '{}')[page]
    if not link or link.ref ~= ARGV[8] then return 'changed' end
    if call('HEXISTS',p..'preview-refs',ref) == 0 then return 'skip' end
    local data = call('GET',key) or '{}'
    if (cjson.decode(data).next or 0) > now then return 'fresh'..data end
    if call('EXISTS',lock) == 1 then return 'busy' end
    if ARGV[9] == '1' and not call('SET',p..'preview-pace',1,'NX','PX',2000) then
        return 'later'
    end
    call('SET',lock,owner,'EX',10)
    return 'fetch'..data
end
if call('GET',lock) ~= owner then return 'skip' end
call('DEL',lock)
if op == 'cancel' then return 'skip' end
local old = cjson.decode(call('GET',key) or '{}')
local new = cjson.decode(ARGV[5])
-- Retain first so a favicon still referenced by this page never reaches zero.
for _,icon in ipairs(new.icons or {}) do retainPreview(p,icon.ref) end
for _,icon in ipairs(old.icons or {}) do releasePreview(p,icon.ref) end
call('SET',key,ARGV[5])
-- Freshness timestamps and HTTP validators are invisible to readers.
local before, after = old.icons or {}, new.icons or {}
local changed = old.value ~= new.value or #before ~= #after
for i,icon in ipairs(before) do
    if not after[i] or after[i].ref ~= icon.ref then changed = true end
end
if changed then call('INCR',p..'title-revision') end
return 'saved'
