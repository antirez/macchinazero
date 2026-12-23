-- Offline, after authenticating the journal and matching the item.
local p,id,alias,action = ARGV[1],ARGV[2],ARGV[3],ARGV[4]
local call, item = redis.call, p..'i:'..id
local author,sub,root,status,parent = unpack(call('HMGET',item,'author','sub','root','status','parent'))
if not author or string.match(author,'^ghost%-') then return 'ok' end
local story = root == id
if action ~= 'detach' and (action == 'delete-story') ~= story then
    return redis.error_reply('Journal item type mismatch')
end
if action == 'delete-story' and call('HEXISTS',item,'drawing') == 1 then
    removeDrawing(p,id,tonumber(ARGV[6]))
    return 'ok'
end
if action == 'delete-story' and call('ZCARD',p..'thread:'..id) > 0 then
    return redis.error_reply('Journal deletion conflicts with a discussion')
end
detachItem(p,id,author,alias)
if action == 'detach' then return 'ok' end
if story then
    eraseStory(p,id,sub,ARGV[5],tonumber(ARGV[6]))
else
    if status == 'live' then call('HINCRBY',p..'i:'..root,'count',-1) end
    removeReply(p,sub,parent,id)
end
call('ZREM',p..'check',id)
call('ZREM',p..'check:'..sub,id)
call('ZREM',p..'screen',id)
call('DEL',p..'reports:'..id,p..'reported-version:'..id,p..'reasons:'..id)
call('HDEL',item,'author','replacement','review','reports')
call('HSET',item,'status','deleted')
call('ZADD',p..'purge',0,id)
return 'ok'
