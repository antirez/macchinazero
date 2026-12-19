-- Build the two public feeds and their counts before serving traffic. The author
-- index can still contain replies to discussions removed by a moderator.
-- Keep those references intact and check membership in the Comments feed.
local call, p = redis.call, ARGV[1]
local progress = p..'upgrade:profile-feeds'
local cursor = call('GET',progress) or '0:0'
if cursor == 'done' then return cursor end
local last, offset = string.match(cursor,'^(%d+):(%d+)$')
offset = tonumber(offset)
local members = call('ZRANGEBYSCORE',p..'members','('..last,'+inf','WITHSCORES','LIMIT',0,32)
local budget = 128
for i=1,#members,2 do
    local name = members[i]
    local account = p..'u:'..name
    local stories, comments = p..'by-stories:'..name, p..'by-comments:'..name
    local rows = call('ZRANGE',p..'by:'..name,offset,offset+budget-1,'WITHSCORES')
    if offset == 0 then call('DEL',stories,comments) end
    for j=1,#rows,2 do
        local id, seq = rows[j], rows[j+1]
        if call('HGET',p..'i:'..id,'root') == id then
            call('ZADD',stories,seq,id)
        elseif call('ZSCORE',p..feedKey('comments',call('HGET',p..'i:'..id,'sub')),id) then
            call('ZADD',comments,seq,id)
        end
    end
    if #rows > 0 then
        local count = call('ZCARD',stories)
        call('HSET',account,'accepted',count+call('ZCARD',comments),'stories',count)
    end
    local processed = #rows/2
    budget = budget - processed
    if budget == 0 then
        cursor = last..':'..(offset+processed)
        call('SET',progress,cursor)
        return cursor
    end
    last, offset = members[i+1], 0
end
cursor = #members == 64 and last..':0' or 'done'
call('SET',progress,cursor)
return cursor
