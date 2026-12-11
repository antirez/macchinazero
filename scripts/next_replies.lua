local p, root, after = ARGV[1], ARGV[2], '('..ARGV[3]
local thread = p..'thread:'..root
local replies = {}
for i=4,#ARGV do
    local child = redis.call('ZRANGEBYSCORE',p..'children:'..ARGV[i],after,'+inf','LIMIT',0,1)[1]
    replies[#replies+1] = child and redis.call('ZSCORE',thread,child) and child or 0
end
return replies
