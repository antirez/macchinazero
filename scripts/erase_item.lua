-- Hide first. The caller only removes this ID from the work list after
-- deleting its immutable body, so retrying after a crash is harmless.
local p, name, id, terms, now = ARGV[1], ARGV[2], ARGV[3], ARGV[4], tonumber(ARGV[5])
local call, item = redis.call, p..'i:'..id
local function get(f) return call('HGET',item,f) end
if not call('ZSCORE',p..'erase-items:'..name,id) then return 'done' end
if get('author') ~= name then return 'purge' end
if get('incoming') or get('status') == 'merging' then return 'wait' end
local root = get('root')
-- Jobs already pending before the cutoff have no scope. Complete their
-- original deletion request. Never republish a hidden or deleted comment.
local scope = call('HGET',p..'erase:'..name,'comments')
local state = call('HGET',p..'i:'..root,'status')
if root ~= id and get('status') == 'live' and (state == 'live' or state == 'discussion') and
    (scope == 'all' or (scope == 'current' and get('archive') == '1')) then
    detachComment(p,id,name,ARGV[6])
    -- Do not acknowledge the job until the superseded text is gone.
    if get('replacement') then return 'purge' end
    call('ZREM',p..'erase-items:'..name,id)
    return 'done'
end
if root == id then
    removeMentions(p,id)
    call('DEL',item..':article')
    call('HDEL',item,'article')
    unlistStory(p,get('sub'),id,now)
    for word in string.gmatch(get('terms') or terms,'%S+') do call('ZREM',p..'word:'..word,id) end
    local link = get('duplicate')
    if link and call('GET',p..'url:'..link) == id then call('DEL',p..'url:'..link) end
    -- Never reopen a moderator-removed story. Preserve merged redirects.
    if get('status') == 'live' then
        local keep = call('ZCARD',p..'thread:'..id) > 0
        call('HSET',item,'status',keep and 'discussion' or 'deleted')
    end
else
    if get('status') == 'live' then call('HINCRBY',p..'i:'..root,'count',-1) end
    removeReply(p,get('sub'),get('parent'),id)
    call('DEL',p..'answers:'..id)
    call('HSET',item,'status','deleted')
end
call('ZREM',p..'check',id)
call('ZREM',p..'check:'..get('sub'),id)
call('ZREM',p..'screen',id)
call('DEL',p..'reports:'..id,p..'reported-version:'..id,p..'reasons:'..id,item..':reactions')
call('HDEL',item,'author','terms','story_text','replacement','community_tags','duplicate','review','reports')
invalidateItem(p,get('sub'),root,root == id)
return 'purge'
