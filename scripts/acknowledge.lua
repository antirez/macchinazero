local p,name = ARGV[1],ARGV[2]
for i=3,#ARGV do
    local id = ARGV[i]
    if redis.call('ZREM',p..'alerts:'..name,id) == 1 then
        local root = redis.call('HGET',p..'i:'..id,'root')
        if root then redis.call('ZREM',p..'notices:'..name..':'..root,id) end
    end
end
return 'ok'
